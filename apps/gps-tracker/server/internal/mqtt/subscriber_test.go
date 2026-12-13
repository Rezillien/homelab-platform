package mqtt

import "testing"

func TestTrackerIDFromTopic(t *testing.T) {
	tests := []struct {
		topic, suffix, want string
		wantErr             bool
	}{
		{"trackers/t-beam-1/location", "location", "t-beam-1", false},
		{"trackers/t-beam-1/shot", "shot", "t-beam-1", false},
		{"gps/trackers/abc/location", "location", "abc", false},
		{"trackers/t-beam-1/shot", "location", "", true},
		{"trackers//location", "location", "", true},
		{"t-beam-1/location", "location", "", true},
		{"location", "location", "", true},
		{"", "location", "", true},
		{"trackers/t-beam-1/location/extra", "location", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.topic, func(t *testing.T) {
			got, err := trackerIDFromTopic(tt.topic, tt.suffix)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("id = %q, want %q", got, tt.want)
			}
		})
	}
}
