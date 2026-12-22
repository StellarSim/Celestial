package universe

import (
	"fmt"
	"math"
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

// Orbit places an object around its parent instead of at a hand-written
// position. Radius is in metres, angle and inclination in degrees.
type Orbit struct {
	Radius      float64 `yaml:"radius"`
	Angle       float64 `yaml:"angle"`
	Inclination float64 `yaml:"inclination"`
}

// ObjectSpec is one instance placed inside a system. Class points at a
// configs/objects entry; the simulator copies its radius, colour and flags.
// With Orbit set, Position is computed at load from the parent (the star by
// default), so the layout stays coherent instead of hand-placed.
type ObjectSpec struct {
	ID       string                 `yaml:"id"`
	Class    string                 `yaml:"class"`
	Name     string                 `yaml:"name"`
	Position Vec3                   `yaml:"position"`
	Parent   string                 `yaml:"parent"`
	Orbit    *Orbit                 `yaml:"orbit"`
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
// system. Available selects which systems a mission currently exposes; a nil
// or empty map means every authored system is available.
type Universe struct {
	Active    string
	Systems   map[string]*System
	Links     []Link
	Available map[string]bool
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
	u.ResetAvailable()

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
		if err := system.resolvePositions(); err != nil {
			return nil, fmt.Errorf("resolving system %s: %w", system.ID, err)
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

// resolvePositions turns orbit/parent declarations into world positions.
// Objects may reference the star or any other object, so resolution is
// recursive with cycle detection rather than order-dependent.
func (s *System) resolvePositions() error {
	index := make(map[string]int, len(s.Objects))
	for i := range s.Objects {
		if _, exists := index[s.Objects[i].ID]; exists {
			return fmt.Errorf("duplicate object id %q", s.Objects[i].ID)
		}
		index[s.Objects[i].ID] = i
	}
	resolved := map[string]Vec3{s.Star.ID: s.Star.Position}

	var resolve func(id string, stack map[string]bool) (Vec3, error)
	resolve = func(id string, stack map[string]bool) (Vec3, error) {
		if pos, ok := resolved[id]; ok {
			return pos, nil
		}
		if stack[id] {
			return Vec3{}, fmt.Errorf("orbit parent cycle at %q", id)
		}
		i, ok := index[id]
		if !ok {
			return Vec3{}, fmt.Errorf("orbit parent %q is not an object", id)
		}
		stack[id] = true
		defer delete(stack, id)

		spec := &s.Objects[i]
		base := s.Star.Position
		if spec.Parent != "" {
			var err error
			base, err = resolve(spec.Parent, stack)
			if err != nil {
				return Vec3{}, err
			}
		}
		pos := spec.Position
		if spec.Orbit != nil {
			if spec.Orbit.Radius <= 0 {
				return Vec3{}, fmt.Errorf("object %q needs a positive orbit radius", id)
			}
			offset := orbitOffset(*spec.Orbit)
			pos = Vec3{X: base.X + offset.X, Y: base.Y + offset.Y, Z: base.Z + offset.Z}
		} else if spec.Parent != "" {
			return Vec3{}, fmt.Errorf("object %q has a parent but no orbit", id)
		}
		spec.Position = pos
		resolved[id] = pos
		return pos, nil
	}

	for i := range s.Objects {
		if _, err := resolve(s.Objects[i].ID, map[string]bool{}); err != nil {
			return err
		}
	}
	return nil
}

func orbitOffset(o Orbit) Vec3 {
	angle := o.Angle * math.Pi / 180.0
	incl := o.Inclination * math.Pi / 180.0
	return Vec3{
		X: o.Radius * math.Cos(angle) * math.Cos(incl),
		Y: o.Radius * math.Sin(incl),
		Z: o.Radius * math.Sin(angle) * math.Cos(incl),
	}
}

// ResetAvailable exposes every authored system. Missions narrow it from
// there through the Lua system API.
func (u *Universe) ResetAvailable() {
	u.Available = make(map[string]bool, len(u.Systems))
	for id := range u.Systems {
		u.Available[id] = true
	}
}

// IsAvailable treats a nil or empty selection as "everything".
func (u *Universe) IsAvailable(id string) bool {
	if len(u.Available) == 0 {
		return true
	}
	return u.Available[id]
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
