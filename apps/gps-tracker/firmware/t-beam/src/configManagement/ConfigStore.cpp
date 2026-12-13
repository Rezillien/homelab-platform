#include "ConfigStore.h"

#include <Preferences.h>

#include "Config.h"

namespace {
constexpr char kPrefsNamespace[] = "tconfig";
constexpr char kKeyTrackerId[] = "trackerId";
constexpr char kKeyWifiSsid[] = "wifiSsid";
constexpr char kKeyWifiPassword[] = "wifiPass";
constexpr char kKeyMqttHost[] = "mqttHost";
constexpr char kKeyMqttPort[] = "mqttPort";
constexpr char kKeyMqttUsername[] = "mqttUser";
constexpr char kKeyMqttPassword[] = "mqttPass";
constexpr char kKeyReportIntervalMs[] = "reportMs";
constexpr char kKeyLoraTxPowerDbm[] = "loraTxDbm";
constexpr char kKeyTeam[] = "team";
} // namespace

String trackerLabelFromMac()
{
    uint64_t mac = ESP.getEfuseMac();
    uint32_t hash = static_cast<uint32_t>(mac) ^ static_cast<uint32_t>(mac >> 32);
    uint32_t code = hash % 308915776UL; // 26^6

    char label[7];
    for (int i = 5; i >= 0; --i) {
        label[i] = 'A' + (code % 26);
        code /= 26;
    }
    label[6] = '\0';

    return String(label);
}

ConfigStore &ConfigStore::instance()
{
    static ConfigStore store;
    return store;
}

void ConfigStore::begin()
{
    RuntimeConfig loaded;
    loaded.wifiSsid = WIFI_SSID;
    loaded.wifiPassword = WIFI_PASSWORD;
    loaded.mqttHost = MQTT_HOST;
    loaded.mqttPort = MQTT_PORT;
    loaded.mqttUsername = MQTT_USERNAME;
    loaded.mqttPassword = MQTT_PASSWORD;
    loaded.reportIntervalMs = REPORT_INTERVAL_MS;
    loaded.loraTxPowerDbm = LORA_TX_POWER_DBM;

    Preferences prefs;
    prefs.begin(kPrefsNamespace, true);
    loaded.trackerId = prefs.getString(kKeyTrackerId, "");
    if (prefs.isKey(kKeyWifiSsid)) {
        loaded.wifiSsid = prefs.getString(kKeyWifiSsid);
    }
    if (prefs.isKey(kKeyWifiPassword)) {
        loaded.wifiPassword = prefs.getString(kKeyWifiPassword);
    }
    if (prefs.isKey(kKeyMqttHost)) {
        loaded.mqttHost = prefs.getString(kKeyMqttHost);
    }
    if (prefs.isKey(kKeyMqttPort)) {
        loaded.mqttPort = prefs.getUShort(kKeyMqttPort);
    }
    if (prefs.isKey(kKeyMqttUsername)) {
        loaded.mqttUsername = prefs.getString(kKeyMqttUsername);
    }
    if (prefs.isKey(kKeyMqttPassword)) {
        loaded.mqttPassword = prefs.getString(kKeyMqttPassword);
    }
    if (prefs.isKey(kKeyReportIntervalMs)) {
        loaded.reportIntervalMs = prefs.getUInt(kKeyReportIntervalMs);
    }
    if (prefs.isKey(kKeyLoraTxPowerDbm)) {
        loaded.loraTxPowerDbm = static_cast<int8_t>(prefs.getChar(kKeyLoraTxPowerDbm));
    }
    if (prefs.isKey(kKeyTeam)) {
        loaded.team = prefs.getString(kKeyTeam);
    }
    prefs.end();

    if (loaded.trackerId.length() == 0) {
        loaded.trackerId = trackerLabelFromMac();
    }

    {
        WriteGuard g(lock_);
        config_ = loaded;
        persist(); // also covers first boot: nothing was in NVS yet, this seeds it
    }

    Serial.printf("ConfigStore: trackerId=%s wifiSsid=\"%s\" mqttHost=%s:%u reportIntervalMs=%u loraTxPowerDbm=%d team=\"%s\"\n",
                  loaded.trackerId.c_str(), loaded.wifiSsid.c_str(), loaded.mqttHost.c_str(), loaded.mqttPort,
                  (unsigned)loaded.reportIntervalMs, (int)loaded.loraTxPowerDbm, loaded.team.c_str());
}

RuntimeConfig ConfigStore::snapshot() const
{
    ReadGuard g(lock_);
    return config_;
}

void ConfigStore::update(const std::function<void(RuntimeConfig &)> &mutator)
{
    WriteGuard g(lock_);
    mutator(config_);
    persist();
}

void ConfigStore::persist() const
{
    Preferences prefs;
    prefs.begin(kPrefsNamespace, false);
    prefs.putString(kKeyTrackerId, config_.trackerId);
    prefs.putString(kKeyWifiSsid, config_.wifiSsid);
    prefs.putString(kKeyWifiPassword, config_.wifiPassword);
    prefs.putString(kKeyMqttHost, config_.mqttHost);
    prefs.putUShort(kKeyMqttPort, config_.mqttPort);
    prefs.putString(kKeyMqttUsername, config_.mqttUsername);
    prefs.putString(kKeyMqttPassword, config_.mqttPassword);
    prefs.putUInt(kKeyReportIntervalMs, config_.reportIntervalMs);
    prefs.putChar(kKeyLoraTxPowerDbm, static_cast<int8_t>(config_.loraTxPowerDbm));
    prefs.putString(kKeyTeam, config_.team);
    prefs.end();
}
