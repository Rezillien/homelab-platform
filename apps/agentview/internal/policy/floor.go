package policy

import "strings"

// The hard floor (D5): what no policy can open, whatever the CRD or the
// RBAC in git say. Checked when a policy is compiled, when the agent names
// a kind, and once more over every response (stripFloor).

// floorKind reports whether group/kind is never served. kind may be what
// the agent typed: any case, singular or plural.
func floorKind(group, kind string) bool {
	if group != "" && group != "core" {
		return false
	}
	k := strings.ToLower(strings.TrimSpace(kind))
	return k == "secret" || k == "secrets"
}

// floorKeys are removed from every response, at any depth. The safe views
// never copy them; this pass is what holds if a view or an expose path
// gets one wrong. The views return env *names* under other keys
// (envNames, envFromNames).
var floorKeys = map[string]bool{
	"env":                true, // values of environment variables
	"envFrom":            true,
	"annotations":        true, // last-applied-configuration holds whole manifests
	"managedFields":      true,
	"terminationMessage": true, // free text written by the container
	"stringData":         true,
	"binaryData":         true,
}

// messageKeys hold free text written by whoever can create the object:
// cut and scrubbed, never removed (they're the useful part of a condition).
var messageKeys = map[string]bool{"message": true}

// maxMessage is how much of a message the agent gets.
const maxMessage = 300

// stripFloor removes floor keys and scrubs messages in place.
func stripFloor(v any) {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			if floorKeys[k] {
				delete(t, k)
				continue
			}
			if s, ok := child.(string); ok && messageKeys[k] {
				t[k] = ScrubMessage(s)
				continue
			}
			stripFloor(child)
		}
	case []any:
		for _, child := range t {
			stripFloor(child)
		}
	}
}
