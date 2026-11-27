package config

import "testing"

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaults(t *testing.T) {
	c, err := Load(nil, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Host != "127.0.0.1" || c.Port != 8080 || c.DBPath == "" || !c.IsLoopback() {
		t.Fatalf("defaults = %+v", c)
	}
}

func TestEnvAndFlagPrecedence(t *testing.T) {
	c, err := Load([]string{"-port", "9000"}, env(map[string]string{"HEPH_PORT": "7000", "HEPH_DB": "/tmp/x.db", "HEPH_HOST": "0.0.0.0"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 9000 || c.DBPath != "/tmp/x.db" || c.Host != "0.0.0.0" || c.IsLoopback() {
		t.Fatalf("got %+v", c)
	}
	if c.Addr() != "0.0.0.0:9000" {
		t.Fatalf("Addr = %s", c.Addr())
	}
}

func TestInvalid(t *testing.T) {
	for _, args := range [][]string{{"-port", "0"}, {"-port", "70000"}, {"-host", ""}, {"extra"}} {
		if _, err := Load(args, env(nil)); err == nil {
			t.Errorf("Load(%v) succeeded, want error", args)
		}
	}
	if _, err := Load(nil, env(map[string]string{"HEPH_PORT": "abc"})); err == nil {
		t.Error("invalid HEPH_PORT accepted")
	}
}
