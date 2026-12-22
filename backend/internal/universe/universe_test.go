package universe

import (
	"path/filepath"
	"runtime"
	"testing"
)

func configsDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "configs")
}

func TestLoadShippedUniverse(t *testing.T) {
	u, err := Load(filepath.Join(configsDir(t), "systems"), filepath.Join(configsDir(t), "universe.yaml"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if u.Active != "sol" {
		t.Errorf("active system = %q, want sol", u.Active)
	}
	for _, id := range []string{"sol", "alpha_centauri"} {
		if _, ok := u.Systems[id]; !ok {
			t.Errorf("missing system %q", id)
		}
	}
	if got := len(u.Links); got != 2 {
		t.Errorf("links = %d, want 2", got)
	}

	sol := u.Systems["sol"]
	if sol.Star.Class != "star_g" {
		t.Errorf("sol star class = %q, want star_g", sol.Star.Class)
	}
	if len(sol.Objects) == 0 {
		t.Fatal("sol should have objects")
	}
	found := map[string]bool{}
	for _, obj := range sol.Objects {
		found[obj.ID] = true
		if obj.Class == "" {
			t.Errorf("object %q has no class", obj.ID)
		}
	}
	for _, id := range []string{"sol_earth", "sol_earth_station", "sol_belt", "sol_wormhole"} {
		if !found[id] {
			t.Errorf("sol missing object %q", id)
		}
	}
}

func TestSystemIDsAreSorted(t *testing.T) {
	u, err := Load(filepath.Join(configsDir(t), "systems"), filepath.Join(configsDir(t), "universe.yaml"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	ids := u.SystemIDs()
	if len(ids) < 2 {
		t.Fatalf("expected at least two systems, got %d", len(ids))
	}
	for i := 1; i < len(ids); i++ {
		if ids[i-1] >= ids[i] {
			t.Errorf("system ids not sorted: %v", ids)
		}
	}
}

func TestActiveSystemFallsBackToFirstSystem(t *testing.T) {
	u := &Universe{
		Systems: map[string]*System{
			"b": {ID: "b", Star: Star{Class: "star"}},
			"a": {ID: "a", Star: Star{Class: "star"}},
		},
	}
	if err := u.validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if u.Active != "a" {
		t.Errorf("active system = %q, want a", u.Active)
	}
}

func TestValidateRejectsUnknownLinkSystem(t *testing.T) {
	u := &Universe{
		Active: "a",
		Systems: map[string]*System{
			"a": {ID: "a", Star: Star{Class: "star"}},
		},
		Links: []Link{{From: "a", To: "missing", Type: "jump_gate"}},
	}
	if err := u.validate(); err == nil {
		t.Fatal("expected unknown link system to fail validation")
	}
}
