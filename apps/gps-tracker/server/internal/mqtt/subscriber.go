// Package mqtt subscribes to tracker location updates published over MQTT,
// as an alternative ingest path to the HTTP API.
package mqtt

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"gps-tracker-server/internal/api"
	"gps-tracker-server/internal/history"
	"gps-tracker-server/internal/tracker"
)

// Config controls how the subscriber connects and which topics it listens on.
type Config struct {
	BrokerURL string // e.g. "tcp://localhost:1883"
	ClientID  string
	Topic     string // e.g. "trackers/+/location" — the '+' segment is the tracker ID
	ShotTopic string // e.g. "trackers/+/shot" — the victim's ID; empty disables this subscription
	Username  string
	Password  string
}

// shotPayload is what a tracker publishes to ShotTopic when it gets shot;
// the victim's tracker ID comes from the topic, same as payload above.
type shotPayload struct {
	ShooterID string     `json:"shooterId"`
	Timestamp *time.Time `json:"timestamp,omitempty"`
}

// Subscribe connects to the broker and feeds incoming positions and shot
// reports into srv: positions go through api.Server.Ingest, the same path
// as HTTP ingest, and shots into srv's store, hub and history.
// It returns a connected client the caller should Disconnect() on shutdown.
func Subscribe(cfg Config, srv *api.Server) (paho.Client, error) {
	handler := func(_ paho.Client, msg paho.Message) {
		handleLocation(srv, msg.Topic(), msg.Payload())
	}

	shotHandler := func(_ paho.Client, msg paho.Message) {
		id, err := trackerIDFromTopic(msg.Topic(), "shot")
		if err != nil {
			log.Printf("mqtt: %v", err)
			return
		}

		var p shotPayload
		if err := json.Unmarshal(msg.Payload(), &p); err != nil {
			log.Printf("mqtt: invalid shot payload on %s: %v", msg.Topic(), err)
			return
		}
		if p.ShooterID == "" {
			log.Printf("mqtt: rejected shot report from %s: empty shooterId", id)
			return
		}

		ts := time.Now().UTC()
		if p.Timestamp != nil {
			ts = *p.Timestamp
		}
		shot := tracker.ShotInfo{ShooterID: p.ShooterID, At: ts}

		srv.Store.SetShot(id, shot)
		srv.Hub.BroadcastShot(id, shot)
		if srv.History != nil {
			if err := srv.History.RecordShot(id, shot); err != nil {
				log.Printf("mqtt: history: %v", err)
			}
		}
	}

	// Subscribing here (rather than once after the initial Connect) matters:
	// AutoReconnect restores the TCP/MQTT connection after a broker restart
	// or network blip, but Paho does not resubscribe topics on its own. This
	// handler fires on every successful connect, including reconnects, so
	// ingest survives the broker bouncing.
	onConnect := func(c paho.Client) {
		if token := c.Subscribe(cfg.Topic, 1, handler); token.Wait() && token.Error() != nil {
			log.Printf("mqtt: subscribe %s failed: %v", cfg.Topic, token.Error())
		} else {
			log.Printf("mqtt: subscribed to %s on %s", cfg.Topic, cfg.BrokerURL)
		}

		if cfg.ShotTopic != "" {
			if token := c.Subscribe(cfg.ShotTopic, 1, shotHandler); token.Wait() && token.Error() != nil {
				log.Printf("mqtt: subscribe %s failed: %v", cfg.ShotTopic, token.Error())
			} else {
				log.Printf("mqtt: subscribed to %s on %s", cfg.ShotTopic, cfg.BrokerURL)
			}
		}
	}

	opts := paho.NewClientOptions().
		AddBroker(cfg.BrokerURL).
		SetClientID(cfg.ClientID).
		SetAutoReconnect(true).
		SetOnConnectHandler(onConnect)
	if cfg.Username != "" {
		opts.SetUsername(cfg.Username)
		opts.SetPassword(cfg.Password)
	}

	client := paho.NewClient(opts)
	if token := client.Connect(); token.Wait() && token.Error() != nil {
		return nil, fmt.Errorf("mqtt connect: %w", token.Error())
	}

	return client, nil
}

// TriggerShot publishes a command telling trackerID to fire its own shot
// right now, over LoRa -- used for on-demand LoRa range testing from the
// game client (click a tracker's pin), not part of the normal
// tracker-reports-getting-shot ingest path above. This is the only message
// in this package that flows server -> tracker rather than tracker ->
// server; the firmware subscribes to this same topic pattern
// ("trackers/<id>/trigger-shot") and reacts by broadcasting a real shot
// packet over LoRa when a message (any payload, even empty) arrives on it.
// There's no reply -- a nil error here only means the MQTT publish itself
// succeeded, not that the tracker received it or that its LoRa broadcast
// reached anyone; whether it did shows up (if at all) as an ordinary "shot"
// event from whichever device actually heard it.
func TriggerShot(client paho.Client, trackerID string) error {
	topic := fmt.Sprintf("trackers/%s/trigger-shot", trackerID)
	token := client.Publish(topic, 1, false, "")
	token.Wait()
	if err := token.Error(); err != nil {
		return fmt.Errorf("publish %s: %w", topic, err)
	}
	return nil
}

// TriggerBuzz publishes a command telling trackerID to sound its onboard
// buzzer right now -- a physical "ping this device" for locating a tracker
// or getting its holder's attention, unrelated to the shot/game-event path
// above. The firmware subscribes to this same topic pattern
// ("trackers/<id>/trigger-buzz") and reacts by playing a short beep pattern
// on any message (any payload, even empty), same shape as TriggerShot.
// There's no reply -- a nil error here only means the MQTT publish itself
// succeeded, not that the tracker received it or actually buzzed.
func TriggerBuzz(client paho.Client, trackerID string) error {
	topic := fmt.Sprintf("trackers/%s/trigger-buzz", trackerID)
	token := client.Publish(topic, 1, false, "")
	token.Wait()
	if err := token.Error(); err != nil {
		return fmt.Errorf("publish %s: %w", topic, err)
	}
	return nil
}

// trackerIDFromTopic extracts the tracker ID from a topic matching
// "trackers/<id>/<suffix>" (suffix is "location" or "shot").
func trackerIDFromTopic(topic, suffix string) (string, error) {
	parts := strings.Split(topic, "/")
	if len(parts) < 3 || parts[len(parts)-1] != suffix {
		return "", fmt.Errorf("unexpected topic shape: %s", topic)
	}
	id := parts[len(parts)-2]
	if id == "" {
		return "", fmt.Errorf("empty tracker id in topic: %s", topic)
	}
	return id, nil
}

// handleLocation ingests one message from the location topic. A bad topic,
// payload or position is logged and dropped with no side effects.
func handleLocation(srv *api.Server, topic string, payload []byte) {
	id, err := trackerIDFromTopic(topic, "location")
	if err != nil {
		log.Printf("mqtt: %v", err)
		return
	}
	report, err := api.DecodeReport(payload)
	if err != nil {
		log.Printf("mqtt: invalid payload on %s: %v", topic, err)
		return
	}
	if _, err := srv.Ingest(id, report, history.SourceMQTT); err != nil {
		log.Printf("mqtt: rejected position from %s: %v", id, err)
	}
}
