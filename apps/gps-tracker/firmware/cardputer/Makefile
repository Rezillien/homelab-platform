.PHONY: build upload monitor flash clean erase

# Both this board and t-beam/ enumerate with the same generic ESP32-S3 USB
# VID:PID, so with both connected PlatformIO can't auto-pick the right one.
# Override: make upload PORT=/dev/ttyACM2 (see `pio device list`).
PORT ?=
PORT_FLAGS = $(if $(PORT),--upload-port $(PORT))
MONITOR_PORT_FLAGS = $(if $(PORT),--port $(PORT))

build:
	pio run

upload:
	pio run -t upload $(PORT_FLAGS)

monitor:
	pio device monitor $(MONITOR_PORT_FLAGS)

flash: upload monitor

clean:
	pio run -t clean

# Wipes the ENTIRE flash (app, LittleFS, NVS/Preferences, everything) --
# for ruling out stale/corrupted flash state. Board is blank after this;
# run `make upload` to flash fresh.
erase:
	pio run -t erase $(PORT_FLAGS)
