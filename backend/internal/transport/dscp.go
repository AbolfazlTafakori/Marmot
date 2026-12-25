package transport

import "strconv"

// dscpNames maps the Differentiated Services class names to their 6-bit code
// points. "ef" (expedited forwarding) is the usual mark for interactive and
// gaming traffic a network should not delay.
var dscpNames = map[string]int{
	"cs0": 0, "cs1": 8, "cs2": 16, "cs3": 24, "cs4": 32, "cs5": 40, "cs6": 48, "cs7": 56,
	"af11": 10, "af12": 12, "af13": 14, "af21": 18, "af22": 20, "af23": 22,
	"af31": 26, "af32": 28, "af33": 30, "af41": 34, "af42": 36, "af43": 38,
	"ef": 46, "le": 1, "voice": 46, "video": 34,
}

// ParseDSCP turns a class name (ef, cs6, af41, …) or a 0–63 number into its
// code point. It reports false for anything out of range or unknown.
func ParseDSCP(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	if v, ok := dscpNames[s]; ok {
		return v, true
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 0 && n <= 63 {
		return n, true
	}
	return 0, false
}
