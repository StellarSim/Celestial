package input

import (
	"fmt"
	"sort"
	"strings"

	"celestial/internal/ship"
)

// Inbound traffic and the protocol catalog. The queue is server state: it
// arrives, expires and is answered here, never on a client.

const (
	maxInboundComms     = 8
	defaultCommLifetime = 60.0
	// How long an answered transmission stays on the wire before it is
	// dropped, so Comms can see the result of its reply.
	answeredCommLinger = 20.0
)

// inboundComm is one transmission waiting for an answer.
type inboundComm struct {
	ID         string
	From       string
	Kind       string
	Priority   int
	Body       string
	Frequency  float64
	Arrived    float64
	Expires    float64
	Options    []string
	Answered   bool
	Protocol   string
	AnsweredAt float64
}

// commProtocol is one reply the crew can give. Apply runs the mechanical
// effect and returns the log line. It is called with the router lock held, so
// it must not take ar.mu itself (ship and simulator locks are fine).
type commProtocol struct {
	ID    string
	Label string
	Apply func(ar *ActionRouter, comm *inboundComm, sh *ship.Ship) (string, error)
}

var commProtocols = map[string]commProtocol{
	"hail": {
		ID: "hail", Label: "HAIL",
		Apply: func(ar *ActionRouter, comm *inboundComm, sh *ship.Ship) (string, error) {
			ar.hailing = true
			ar.hailTarget = comm.From
			ar.frequency = comm.Frequency
			return fmt.Sprintf("Channel open to %s on %.1f MHz.", comm.From, comm.Frequency), nil
		},
	},
	"identify": {
		ID: "identify", Label: "IDENTIFY",
		Apply: func(ar *ActionRouter, comm *inboundComm, sh *ship.Ship) (string, error) {
			if target := ar.simulator.GetShip(comm.From); target != nil {
				sh.SetTarget(comm.From)
				return fmt.Sprintf("Identified %s (%s).", comm.From, target.GetFaction()), nil
			}
			return "Identifying on all frequencies.", nil
		},
	},
	"request_dock": {
		ID: "request_dock", Label: "REQUEST DOCK",
		Apply: func(ar *ActionRouter, comm *inboundComm, sh *ship.Ship) (string, error) {
			ar.dockClearance[comm.From] = true
			return fmt.Sprintf("Docking clearance granted for %s.", comm.From), nil
		},
	},
	"request_surrender": {
		ID: "request_surrender", Label: "DEMAND SURRENDER",
		Apply: func(ar *ActionRouter, comm *inboundComm, sh *ship.Ship) (string, error) {
			if ar.simulator.SetShipFaction(comm.From, "neutral") {
				return fmt.Sprintf("%s stands down.", comm.From), nil
			}
			return "The demand is logged; no contact responds.", nil
		},
	},
	"warn_of_attack": {
		ID: "warn_of_attack", Label: "WARN OF ATTACK",
		Apply: func(ar *ActionRouter, comm *inboundComm, sh *ship.Ship) (string, error) {
			if target := ar.simulator.GetShip(comm.From); target != nil {
				target.SetAlertLevel("yellow")
				return fmt.Sprintf("Warning relayed; %s is on alert.", comm.From), nil
			}
			return "Warning broadcast on all channels.", nil
		},
	},
	"request_medical": {
		ID: "request_medical", Label: "REQUEST MEDICAL",
		Apply: func(ar *ActionRouter, comm *inboundComm, sh *ship.Ship) (string, error) {
			if sh.StoresSnapshot().Provisions < 5 {
				return "", fmt.Errorf("no medical supplies (dock to resupply)")
			}
			role, healed := sh.HealMostHurtCrew(20)
			if healed <= 0 {
				return "Medical team on standby; no casualties aboard.", nil
			}
			sh.ConsumeProvisions(5)
			return fmt.Sprintf("Medical aid: %s treated (+%.0f health).", role, healed), nil
		},
	},
	"negotiate": {
		ID: "negotiate", Label: "NEGOTIATE",
		Apply: func(ar *ActionRouter, comm *inboundComm, sh *ship.Ship) (string, error) {
			if ar.simulator.SetShipAggression(comm.From, 0) {
				return fmt.Sprintf("Negotiation window open; %s holds fire.", comm.From), nil
			}
			return "Negotiation request logged; no contact responds.", nil
		},
	},
}

// defaultCommOptions is offered when a mission names no options.
var defaultCommOptions = []string{"hail", "identify"}

// QueueInboundComm puts a transmission from a mission into the inbound queue
// and announces it. It is the Lua `send_comm` target.
func (ar *ActionRouter) QueueInboundComm(data map[string]interface{}) bool {
	from := dictString(data, "from")
	if from == "" {
		from = "UNKNOWN"
	}
	kind := dictString(data, "kind")
	if kind == "" {
		kind = "hail"
	}
	priority, ok := dictInt(data, "priority")
	if !ok || priority < 0 {
		priority = 1
	}
	if priority > 3 {
		priority = 3
	}
	body := dictString(data, "body")
	frequency, _ := dictFloat(data, "frequency")
	lifetime, ok := dictFloat(data, "lifetime")
	if !ok || lifetime <= 0 {
		lifetime = defaultCommLifetime
	}
	options := normalizeCommOptions(dictStrings(data, "options"))

	now := ar.simulator.GetCurrentTime()

	ar.mu.Lock()
	if len(ar.inbound) >= maxInboundComms {
		ar.mu.Unlock()
		return false
	}
	if frequency <= 0 {
		frequency = ar.frequency
	}
	ar.commSeq++
	comm := inboundComm{
		ID:        fmt.Sprintf("comm_%d", ar.commSeq),
		From:      from,
		Kind:      kind,
		Priority:  priority,
		Body:      body,
		Frequency: frequency,
		Arrived:   now,
		Expires:   now + lifetime,
		Options:   options,
	}
	ar.inbound = append(ar.inbound, comm)
	ar.mu.Unlock()

	if ar.broadcast != nil {
		ar.broadcast("incoming_comm", commWire(comm))
	}
	return true
}

// InboundComms is the wire shape of the queue.
func (ar *ActionRouter) InboundComms() []map[string]interface{} {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	out := make([]map[string]interface{}, 0, len(ar.inbound))
	for _, c := range ar.inbound {
		out = append(out, commWire(c))
	}
	return out
}

// updateComms expires unanswered transmissions and drops old answered ones.
// Called once per sim tick.
func (ar *ActionRouter) updateComms() {
	now := ar.simulator.GetCurrentTime()

	ar.mu.Lock()
	defer ar.mu.Unlock()

	kept := ar.inbound[:0]
	for _, c := range ar.inbound {
		if c.Answered {
			if now >= c.AnsweredAt+answeredCommLinger {
				continue
			}
		} else if now >= c.Expires {
			ar.appendCommsLogLocked(fmt.Sprintf("MISSED: %s (%s)", c.From, c.Kind))
			continue
		}
		kept = append(kept, c)
	}
	ar.inbound = kept
}

// handleCommRespond answers a transmission with one of its offered protocols.
func (ar *ActionRouter) handleCommRespond(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	if !sh.SubsystemOnline("comms") {
		return fmt.Errorf("comms are offline")
	}

	d := valueDict(action)
	commID := dictString(d, "comm_id")
	protocolID := dictString(d, "protocol")
	if commID == "" || protocolID == "" {
		return fmt.Errorf("respond requires comm_id and protocol")
	}
	protocol, ok := commProtocols[protocolID]
	if !ok {
		return fmt.Errorf("unknown protocol: %s", protocolID)
	}

	ar.mu.Lock()
	var comm *inboundComm
	for i := range ar.inbound {
		if ar.inbound[i].ID == commID {
			comm = &ar.inbound[i]
			break
		}
	}
	if comm == nil {
		ar.mu.Unlock()
		return fmt.Errorf("no such transmission: %s", commID)
	}
	if comm.Answered {
		ar.mu.Unlock()
		return fmt.Errorf("transmission %s is already answered", commID)
	}
	if !containsString(comm.Options, protocolID) {
		ar.mu.Unlock()
		return fmt.Errorf("%s is not an option for this transmission", protocolID)
	}

	line, err := protocol.Apply(ar, comm, sh)
	if err != nil {
		ar.mu.Unlock()
		return err
	}

	comm.Answered = true
	comm.Protocol = protocolID
	comm.AnsweredAt = ar.simulator.GetCurrentTime()
	from := comm.From
	ar.appendCommsLogLocked(fmt.Sprintf("%s: %s", from, line))
	ar.mu.Unlock()

	ar.emitCrewAction("comm_response", map[string]interface{}{
		"comm_id": commID, "from": from, "protocol": protocolID,
	})
	return nil
}

// DockingClearance lists the targets Comms has cleared for docking.
func (ar *ActionRouter) DockingClearance() []string {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	out := make([]string, 0, len(ar.dockClearance))
	for id := range ar.dockClearance {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// consumeDockClearance reports (and clears) a granted clearance.
func (ar *ActionRouter) consumeDockClearance(targetID string) bool {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	if !ar.dockClearance[targetID] {
		return false
	}
	delete(ar.dockClearance, targetID)
	return true
}

// requestDockClearance opens a challenge from the station when a ship tries to
// dock without a clearance. The station answers through the same queue Comms
// already works, so the handshake needs no extra station.
func (ar *ActionRouter) requestDockClearance(stationID string) bool {
	ar.mu.Lock()
	for _, c := range ar.inbound {
		if !c.Answered && c.From == stationID {
			ar.mu.Unlock()
			return true
		}
	}
	ar.mu.Unlock()

	return ar.QueueInboundComm(map[string]interface{}{
		"from":     stationID,
		"kind":     "challenge",
		"priority": 2,
		"body":     "Approaching vessel, this is station traffic control. State your business.",
		"lifetime": 90.0,
		"options":  []string{"request_dock", "identify", "hail"},
	})
}

// appendCommsLogLocked keeps the comms transcript bounded. Caller holds ar.mu.
func (ar *ActionRouter) appendCommsLogLocked(entry string) {
	ar.commsLog = append(ar.commsLog, entry)
	if len(ar.commsLog) > 100 {
		ar.commsLog = ar.commsLog[len(ar.commsLog)-100:]
	}
}

func commWire(c inboundComm) map[string]interface{} {
	out := map[string]interface{}{
		"id":        c.ID,
		"from":      c.From,
		"kind":      c.Kind,
		"priority":  c.Priority,
		"body":      c.Body,
		"frequency": c.Frequency,
		"arrived":   c.Arrived,
		"expires":   c.Expires,
		"options":   commOptionsWire(c.Options),
		"answered":  c.Answered,
	}
	if c.Protocol != "" {
		out["protocol"] = c.Protocol
	}
	return out
}

func commOptionsWire(ids []string) []interface{} {
	out := make([]interface{}, 0, len(ids))
	for _, id := range ids {
		p, ok := commProtocols[id]
		if !ok {
			continue
		}
		out = append(out, map[string]interface{}{"id": p.ID, "label": p.Label})
	}
	return out
}

func normalizeCommOptions(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, ok := commProtocols[id]; !ok || containsString(out, id) {
			continue
		}
		out = append(out, id)
	}
	if len(out) == 0 {
		out = append(out, defaultCommOptions...)
	}
	return out
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// dictStrings reads a string list that may arrive as []string (Go callers) or
// []interface{} (JSON).
func dictStrings(d map[string]interface{}, key string) []string {
	v, ok := d[key]
	if !ok {
		return nil
	}
	switch list := v.(type) {
	case []string:
		return list
	case []interface{}:
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if list == "" {
			return nil
		}
		return []string{list}
	default:
		return nil
	}
}
