package terminal

// nameToKey resolves the names keyInfo gives the keys
var nameToKey map[string]Key

func init() {
	nameToKey = make(map[string]Key, len(keyInfo))
	for k, info := range keyInfo {
		if info.name != "" {
			nameToKey[info.name] = Key(k)
		}
	}
	nameToKey["shift_tab"] = KeyBacktab
}

// KeyName returns the canonical string name for a Key constant
// Returns empty string for KeyNone and KeyRune
func KeyName(k Key) string {
	if int(k) < len(keyInfo) {
		return keyInfo[k].name
	}
	return ""
}

// KeyByName resolves a canonical name to a Key constant
// Returns KeyNone and false if name is unknown
func KeyByName(name string) (Key, bool) {
	k, ok := nameToKey[name]
	return k, ok
}
