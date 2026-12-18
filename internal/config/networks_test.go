package config

import "testing"

func TestLoadVersion7HasNoNetworksAndSavesTheCurrentVersion(t *testing.T) {
	path := writeConfig(t, `{"version":7,"spaces":[{"name":"home","default":true,"number":1}],
		"groups":[{"name":"prod"}],"connections":{}}`)
	c, err := Load(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Networks) != 0 || c.Groups[0].Network != "" || c.Spaces[0].Network != "" {
		t.Errorf("networks = %v, group %q, space %q, want none", c.Networks, c.Groups[0].Network, c.Spaces[0].Network)
	}
	if again, err := Load(path, nil); err != nil || again.Version != Version {
		t.Errorf("saved version %v (%v), want %d", again.Version, err, Version)
	}
}
