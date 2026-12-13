#include "ConfigStore.h"

#include <LittleFS.h>
#include <Preferences.h>

namespace {
constexpr char kPrefsNamespace[] = "cardputer";
constexpr char kGpsReportingKey[] = "gps_on";

String jsonEscape(const String &in)
{
    String out;
    out.reserve(in.length());
    for (unsigned int i = 0; i < in.length(); i++) {
        char c = in[i];
        if (c == '"' || c == '\\')
            out += '\\';
        out += c;
    }
    return out;
}

// Pulls out "key":"value" from a JSON object written by jsonEscape() above --
// not a general JSON parser, just the inverse of that specific escaping, for
// the fixed 3-field shape saveTrackerConfig() writes. Returns "" if the key
// isn't found.
String extractJsonString(const String &json, const String &key)
{
    String needle = "\"" + key + "\":\"";
    int start = json.indexOf(needle);
    if (start < 0)
        return String();
    start += needle.length();

    String out;
    for (int i = start; i < (int)json.length(); i++) {
        char c = json[i];
        if (c == '\\' && i + 1 < (int)json.length()) {
            out += json[++i];
        } else if (c == '"') {
            break;
        } else {
            out += c;
        }
    }
    return out;
}
} // namespace

namespace ConfigStore {

void begin()
{
    Serial.println("ConfigStore: LittleFS.begin(true) -- first boot may format, can take a few seconds");
    bool mounted = LittleFS.begin(true);
    Serial.printf("ConfigStore: LittleFS mounted=%d, total=%u used=%u\n", mounted, (unsigned)LittleFS.totalBytes(),
                  (unsigned)LittleFS.usedBytes());

    if (!LittleFS.exists("/configs")) {
        bool ok = LittleFS.mkdir("/configs");
        Serial.printf("ConfigStore: created /configs, ok=%d\n", ok);
    }
}

bool saveTrackerConfig(const TrackerFullConfig &config)
{
    String path = "/configs/" + config.trackerId + ".json";
    File f = LittleFS.open(path, "w");
    if (!f) {
        return false;
    }

    // Numeric fields go through jsonEscape() too (there's nothing to
    // escape in a base-10 number, but String's implicit conversion makes
    // this free) and are quoted like every other value here -- this store
    // was never a general JSON parser/writer, just the fixed shape
    // saveTrackerConfig()/loadTrackerConfig() agree on between themselves,
    // and one string-shaped value type is simpler than mixing quoted and
    // unquoted. Cast the byte-sized loraTxPowerDbm to int first: Arduino's
    // Print::print(int8_t) resolves to the char overload (prints a raw
    // character, not a number) since int8_t and char are the same
    // underlying type.
    f.print("{");
    f.print("\"trackerId\":\"" + jsonEscape(config.trackerId) + "\",");
    f.print("\"ssid\":\"" + jsonEscape(config.ssid) + "\",");
    f.print("\"password\":\"" + jsonEscape(config.password) + "\",");
    f.print("\"mqttHost\":\"" + jsonEscape(config.mqttHost) + "\",");
    f.print("\"mqttPort\":\"" + String(config.mqttPort) + "\",");
    f.print("\"mqttUsername\":\"" + jsonEscape(config.mqttUsername) + "\",");
    f.print("\"mqttPassword\":\"" + jsonEscape(config.mqttPassword) + "\",");
    f.print("\"reportIntervalMs\":\"" + String(config.reportIntervalMs) + "\",");
    f.print("\"loraTxPowerDbm\":\"" + String((int)config.loraTxPowerDbm) + "\",");
    f.print("\"team\":\"" + jsonEscape(config.team) + "\"");
    f.print("}");

    f.close();
    return true;
}

std::vector<TrackerConfigSummary> listTrackerConfigs()
{
    std::vector<TrackerConfigSummary> configs;

    File dir = LittleFS.open("/configs");
    if (!dir || !dir.isDirectory()) {
        Serial.println("ConfigStore: /configs missing or not a directory");
        return configs;
    }

    for (File file = dir.openNextFile(); file; file = dir.openNextFile()) {
        if (file.isDirectory())
            continue;

        // file.name() may come back as a full path or just the basename
        // depending on the core version -- normalize to be safe.
        String name = file.name();
        int slash = name.lastIndexOf('/');
        if (slash >= 0)
            name = name.substring(slash + 1);
        if (!name.endsWith(".json"))
            continue;

        String trackerId = name.substring(0, name.length() - 5); // strip ".json"

        String content;
        content.reserve(file.size());
        while (file.available()) {
            content += (char)file.read();
        }

        TrackerConfigSummary summary;
        summary.trackerId = trackerId;
        summary.ssid = extractJsonString(content, "ssid");
        configs.push_back(summary);
    }

    return configs;
}

bool loadTrackerConfig(const String &trackerId, TrackerFullConfig &outConfig)
{
    String path = "/configs/" + trackerId + ".json";
    File f = LittleFS.open(path, "r");
    if (!f) {
        return false;
    }

    String content;
    content.reserve(f.size());
    while (f.available()) {
        content += (char)f.read();
    }
    f.close();

    // trackerId comes from the filename, not the JSON body -- see this
    // function's doc in ConfigStore.h.
    outConfig.trackerId = trackerId;
    outConfig.ssid = extractJsonString(content, "ssid");
    outConfig.password = extractJsonString(content, "password");
    outConfig.mqttHost = extractJsonString(content, "mqttHost");
    outConfig.mqttPort = (uint16_t)extractJsonString(content, "mqttPort").toInt();
    outConfig.mqttUsername = extractJsonString(content, "mqttUsername");
    outConfig.mqttPassword = extractJsonString(content, "mqttPassword");
    outConfig.reportIntervalMs = (uint32_t)extractJsonString(content, "reportIntervalMs").toInt();
    outConfig.loraTxPowerDbm = (int8_t)extractJsonString(content, "loraTxPowerDbm").toInt();
    outConfig.team = extractJsonString(content, "team");
    return true;
}

bool deleteTrackerConfig(const String &trackerId)
{
    String path = "/configs/" + trackerId + ".json";
    if (!LittleFS.exists(path)) {
        return false;
    }
    return LittleFS.remove(path);
}

bool isGpsReportingEnabled()
{
    Preferences prefs;
    prefs.begin(kPrefsNamespace, true);
    bool enabled = prefs.getBool(kGpsReportingKey, false);
    prefs.end();
    return enabled;
}

void setGpsReportingEnabled(bool enabled)
{
    Preferences prefs;
    prefs.begin(kPrefsNamespace, false);
    prefs.putBool(kGpsReportingKey, enabled);
    prefs.end();
}

} // namespace ConfigStore
