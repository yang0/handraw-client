package server

// A primary name can have multiple aliases. A contested alias must not
// join two independent people, even when they occur in separate windows.
type scanAliasOwners map[string]string

func weakScanAlias(key string) bool {
	switch key {
	case "", "我", "你", "他", "她", "它", "本人", "自己", "朕", "臣", "殿下", "陛下", "大人", "将军", "大将军", "老头", "父亲", "母亲", "姐姐", "弟弟", "哥哥", "妹妹", "父皇", "母后", "他爹":
		return true
	}
	return false
}

func (owners scanAliasOwners) record(entries []scanExtractEntity) {
	for _, entry := range entries {
		key := normEntityKey(entry.Name)
		for _, a := range entry.Aliases {
			alias := normEntityKey(a)
			if alias == key || weakScanAlias(alias) {
				continue
			}
			if owner, ok := owners[alias]; ok && owner != key {
				owners[alias] = ""
			} else {
				owners[alias] = key
			}
		}
	}
}

func (owners scanAliasOwners) unique(name string, aliases []string) []string {
	var out []string
	key := normEntityKey(name)
	for _, a := range aliases {
		if alias := normEntityKey(a); alias != key && owners[alias] == key {
			out = append(out, a)
		}
	}
	return out
}

func scanHasAlias(aliases []string, key string) bool {
	if weakScanAlias(key) {
		return false
	}
	for _, a := range aliases {
		if normEntityKey(a) == key {
			return true
		}
	}
	return false
}
