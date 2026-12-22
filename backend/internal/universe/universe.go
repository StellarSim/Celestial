package universe

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"gopkg.in/yaml.v3"
)

// Vec3 is a position in metres for system space or light-years for galaxy
// space, depending on which struct holds it.
type Vec3 struct {
	X float64 `yaml:"x" json:"x"`
	Y float64 `yaml:"y" json:"y"`
	Z float64 `yaml:"z" json:"z"`
}

// Star describes the system's primary. It is spawned as a normal object, so
// scanning, sensors and rendering all use the same entity model.
type Star struct {
	ID          string  `yaml:"id"`
	Class       string  `yaml:"class"`
	Name        string  `yaml:"name"`
	Position    Vec3    `yaml:"position"`
	LightEnergy float64 `yaml:"light_energy"`
}

// ObjectSpec is one instance placed inside a system. Class points at a
// configs/objects entry; the simulator copies its radius, colour and flags.
type ObjectSpec struct {
	ID       string                 `yaml:"id"`
	Class    string                 `yaml:"class"`
	Name     string                 `yaml:"name"`
	Position Vec3                   `yaml:"position"`
	Data     map[string]interface{} `yaml:"data"`
}

// System is one solar system. Position is its place in the galaxy; objects
// use local world coordinates inside the active system.
type System struct {
	ID          string       `yaml:"id"`
	Name        string       `yaml:"name"`
	Description string       `yaml:"description"`
	Position    Vec3         `yaml:"position"`
	Star        Star         `yaml:"star"`
	Objects     []ObjectSpec `yaml:"objects"`
}

// Link is a route between two systems. Type is jump_gate, wormhole or any
// other content-defined label. Gate names the object in From; ArrivalGate
// names the object in To.
type Link struct {
	From          string  `yaml:"from" json:"from"`
	To            string  `yaml:"to" json:"to"`
	Type          string  `yaml:"type" json:"type"`
	TravelSeconds float64 `yaml:"travel_seconds" json:"travel_seconds"`
	Gate          string  `yaml:"gate" json:"gate"`
	ArrivalGate   string  `yaml:"arrival_gate" json:"arrival_gate"`
}

type config struct {
	ActiveSystem string `yaml:"active_system"`
	Links        []Link `yaml:"links"`
}

// Universe is the loaded galaxy graph plus the authored contents of each
// system.
type Universe struct {
	Active  string
	Systems map[string]*System
	Links   []Link
}

// Load reads every system file and the universe-level graph file.
func Load(systemsDir, configPath string) (*Universe, error) {
	systems, err := loadSystems(systemsDir)
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("reading universe config: %w", err)
	}

	var cfg config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing universe config: %w", err)
	}

	u := &Universe{Active: cfg.ActiveSystem, Systems: systems, Links: cfg.Links}
	if err := u.validate(); err != nil {
		return nil, err
	}

	return u, nil
}

func loadSystems(dir string) (map[string]*System, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading systems directory: %w", err)
	}

	systems := make(map[string]*System)
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".yaml" {
			continue
		}

		path := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading system %s: %w", entry.Name(), err)
		}

		var system System
		if err := yaml.Unmarshal(data, &system); err != nil {
			return nil, fmt.Errorf("parsing system %s: %w", entry.Name(), err)
		}
		if system.ID == "" {
			system.ID = entry.Name()[:len(entry.Name())-len(filepath.Ext(entry.Name()))]
		}
		if _, exists := systems[system.ID]; exists {
			return nil, fmt.Errorf("duplicate system id %q", system.ID)
		}
		if system.Star.ID == "" {
			system.Star.ID = system.ID + "_star"
		}
		if system.Star.Name == "" {
			system.Star.Name = system.Name
		}
		systems[system.ID] = &system
	}

	if len(systems) == 0 {
		return nil, fmt.Errorf("no systems found in %s", dir)
	}

	return systems, nil
}

func (u *Universe) validate() error {
	if len(u.Systems) == 0 {
		return fmt.Errorf("universe has no systems")
	}
	if u.Active == "" {
		ids := u.SystemIDs()
		u.Active = ids[0]
	}
	if _, ok := u.Systems[u.Active]; !ok {
		return fmt.Errorf("active system %q is not defined", u.Active)
	}
	for _, system := range u.Systems {
		if system.Star.Class == "" {
			return fmt.Errorf("system %q star needs a class", system.ID)
		}
		seen := map[string]bool{system.Star.ID: true}
		for _, obj := range system.Objects {
			if obj.ID == "" {
				return fmt.Errorf("system %q has an object without an id", system.ID)
			}
			if obj.Class == "" {
				return fmt.Errorf("system %q object %q needs a class", system.ID, obj.ID)
			}
			if seen[obj.ID] {
				return fmt.Errorf("system %q has duplicate object id %q", system.ID, obj.ID)
			}
			seen[obj.ID] = true
		}
	}
	for _, link := range u.Links {
		from, ok := u.Systems[link.From]
		if !ok {
			return fmt.Errorf("link references unknown system %q", link.From)
		}
		to, ok := u.Systems[link.To]
		if !ok {
			return fmt.Errorf("link references unknown system %q", link.To)
		}
		if link.TravelSeconds <= 0 {
			return fmt.Errorf("link %s -> %s needs a positive travel time", link.From, link.To)
		}
		if link.Gate == "" || link.ArrivalGate == "" {
			return fmt.Errorf("link %s -> %s needs gate and arrival_gate", link.From, link.To)
		}
		if !from.hasObject(link.Gate) {
			return fmt.Errorf("link %s -> %s references unknown gate %q in %s", link.From, link.To, link.Gate, link.From)
		}
		if !to.hasObject(link.ArrivalGate) {
			return fmt.Errorf("link %s -> %s references unknown arrival_gate %q in %s", link.From, link.To, link.ArrivalGate, link.To)
		}
	}
	return nil
}

func (s *System) hasObject(id string) bool {
	if s.Star.ID == id {
		return true
	}
	for _, obj := range s.Objects {
		if obj.ID == id {
			return true
		}
	}
	return false
}

// SystemIDs returns the system ids in deterministic order.
func (u *Universe) SystemIDs() []string {
	ids := make([]string, 0, len(u.Systems))
	for id := range u.Systems {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (u *Universe) System(id string) (*System, bool) {
	system, ok := u.Systems[id]
	return system, ok
}

func (u *Universe) ActiveSystem() *System {
	return u.Systems[u.Active]
}
