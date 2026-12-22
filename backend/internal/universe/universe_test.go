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
	for _, link := range u.Links {
		if link.From == "sol" && link.To == "alpha_centauri" {
			if link.Gate != "sol_wormhole" || link.ArrivalGate != "alpha_wormhole" {
				t.Errorf("sol -> alpha gates = %q / %q", link.Gate, link.ArrivalGate)
			}
		}
		if link.From == "alpha_centauri" && link.To == "sol" {
			if link.Gate != "alpha_wormhole" || link.ArrivalGate != "sol_wormhole" {
				t.Errorf("alpha -> sol gates = %q / %q", link.Gate, link.ArrivalGate)
			}
		}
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

func TestOrbitPositionsResolveAgainstParents(t *testing.T) {
	s := &System{
		ID:   "s",
		Star: Star{ID: "star", Class: "star", Position: Vec3{X: 100}},
		Objects: []ObjectSpec{
			{ID: "moon", Class: "moon", Parent: "planet", Orbit: &Orbit{Radius: 10, Angle: 0}},
			{ID: "planet", Class: "planet", Orbit: &Orbit{Radius: 100, Angle: 0}},
		},
	}
	if err := s.resolvePositions(); err != nil {
		t.Fatalf("resolvePositions: %v", err)
	}

	positions := map[string]Vec3{}
	for _, obj := range s.Objects {
		positions[obj.ID] = obj.Position
	}
	if got := positions["planet"].X; got != 200 {
		t.Errorf("planet x = %.1f, want 200 (star + orbit)", got)
	}
	if got := positions["moon"].X; got != 210 {
		t.Errorf("moon x = %.1f, want 210 (planet + orbit)", got)
	}
}

func TestOrbitResolutionRejectsBadParents(t *testing.T) {
	cases := map[string][]ObjectSpec{
		"unknown parent": {
			{ID: "a", Class: "x", Parent: "missing", Orbit: &Orbit{Radius: 10}},
		},
		"cycle": {
			{ID: "a", Class: "x", Parent: "b", Orbit: &Orbit{Radius: 10}},
			{ID: "b", Class: "x", Parent: "a", Orbit: &Orbit{Radius: 10}},
		},
		"parent without orbit": {
			{ID: "a", Class: "x", Parent: "b"},
			{ID: "b", Class: "x", Orbit: &Orbit{Radius: 10}},
		},
		"zero radius": {
			{ID: "a", Class: "x", Orbit: &Orbit{Radius: 0}},
		},
	}
	for name, objects := range cases {
		s := &System{ID: "s", Star: Star{ID: "star", Class: "star"}, Objects: objects}
		if err := s.resolvePositions(); err == nil {
			t.Errorf("%s: expected an error", name)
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

func linkedUniverse(gate, arrivalGate string, travelSeconds float64) *Universe {
	return &Universe{
		Active: "a",
		Systems: map[string]*System{
			"a": {
				ID: "a", Star: Star{ID: "a_star", Class: "star"},
				Objects: []ObjectSpec{{ID: "a_gate", Class: "wormhole"}},
			},
			"b": {
				ID: "b", Star: Star{ID: "b_star", Class: "star"},
				Objects: []ObjectSpec{{ID: "b_gate", Class: "wormhole"}},
			},
		},
		Links: []Link{{
			From: "a", To: "b", Type: "jump_gate",
			TravelSeconds: travelSeconds, Gate: gate, ArrivalGate: arrivalGate,
		}},
	}
}

func TestValidateAcceptsLinkedGates(t *testing.T) {
	if err := linkedUniverse("a_gate", "b_gate", 300).validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestValidateRejectsBadLinks(t *testing.T) {
	cases := map[string]*Universe{
		"missing gate":         linkedUniverse("", "b_gate", 300),
		"missing arrival gate": linkedUniverse("a_gate", "", 300),
		"unknown gate":         linkedUniverse("missing", "b_gate", 300),
		"unknown arrival gate": linkedUniverse("a_gate", "missing", 300),
		"nonpositive travel":   linkedUniverse("a_gate", "b_gate", 0),
	}
	for name, u := range cases {
		if err := u.validate(); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}
