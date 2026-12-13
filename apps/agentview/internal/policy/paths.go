package policy

import (
	"strings"

	"k8s.io/apimachinery/pkg/runtime"
)

// Paths address fields in an object's JSON form (unstructured content):
// "spec.nodeName", or "spec.containers[*].name" for every element of a
// list. The last segment is copied whole, so a view names a subtree only
// when everything under it is safe (labels, resource quantities).

func split(path string) []string { return strings.Split(path, ".") }

// copyPath copies src's value at segs into dst, creating what's needed.
// Missing fields are skipped: no empty maps for things the object lacks.
func copyPath(src, dst map[string]any, segs []string) {
	seg := segs[0]
	key, list := strings.CutSuffix(seg, "[*]")
	v, ok := src[key]
	if !ok || v == nil {
		return
	}
	if !list {
		if len(segs) == 1 {
			dst[key] = runtime.DeepCopyJSONValue(v)
			return
		}
		child, ok := v.(map[string]any)
		if !ok {
			return
		}
		out, had := dst[key].(map[string]any)
		if !had {
			out = map[string]any{}
		}
		copyPath(child, out, segs[1:])
		if len(out) > 0 {
			dst[key] = out
		}
		return
	}
	items, ok := v.([]any)
	if !ok {
		return
	}
	// Keep the list's length and order, so several paths into the same
	// list fill the same elements.
	out, had := dst[key].([]any)
	if !had || len(out) != len(items) {
		out = make([]any, len(items))
	}
	for i, item := range items {
		if len(segs) == 1 {
			if _, isMap := item.(map[string]any); !isMap {
				out[i] = runtime.DeepCopyJSONValue(item) // a list of scalars: copy them
			}
			continue // a list of maps needs a field after [*]
		}
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		o, _ := out[i].(map[string]any)
		if o == nil {
			o = map[string]any{}
		}
		copyPath(m, o, segs[1:])
		out[i] = o
	}
	dst[key] = out
}

// scalarAt returns the value at a dotted path without wildcards, if it is a
// string, number or bool. A path through a list, or to a map or a list,
// gives nothing: expose can't pull in a subtree (D4).
func scalarAt(src map[string]any, segs []string) (any, bool) {
	var cur any = src
	for _, seg := range segs {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[seg]; !ok {
			return nil, false
		}
	}
	switch cur.(type) {
	case string, bool, int64, float64, int, int32:
		return cur, true
	}
	return nil, false
}

// setAt sets a scalar at a dotted path, creating maps. It fails (and sets
// nothing) if something on the way isn't a map.
func setAt(dst map[string]any, segs []string, v any) bool {
	cur := dst
	for _, seg := range segs[:len(segs)-1] {
		next, ok := cur[seg]
		if !ok {
			m := map[string]any{}
			cur[seg] = m
			cur = m
			continue
		}
		if cur, ok = next.(map[string]any); !ok {
			return false
		}
	}
	cur[segs[len(segs)-1]] = v
	return true
}
