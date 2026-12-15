package routeplan

import "strings"

// Account pools and session pools share one selection rule set: a named
// list of member ids (provider account ids, or session ids), picked
// round-robin or least-used, skipping unhealthy members.

const (
	PoolRoundRobin = "round-robin"
	PoolLeastUsed  = "least-used"
)

// NormalizePoolStrategy accepts the pool selection strategies.
func NormalizePoolStrategy(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", PoolRoundRobin:
		return PoolRoundRobin, true
	case PoolLeastUsed:
		return PoolLeastUsed, true
	}
	return "", false
}

// PoolMember is one pool entry with its health and use count.
type PoolMember struct {
	ID      string
	Healthy bool
	Used    int
}

// SelectPoolMember picks a healthy member. cursor is the round-robin
// start; the returned next cursor should be stored for the next call.
// ok is false when no member is healthy.
func SelectPoolMember(members []PoolMember, strategy string, cursor int) (index, next int, ok bool) {
	n := len(members)
	if n == 0 {
		return 0, cursor, false
	}
	name, valid := NormalizePoolStrategy(strategy)
	if !valid {
		name = PoolRoundRobin
	}
	if name == PoolLeastUsed {
		best := -1
		for i, member := range members {
			if !member.Healthy {
				continue
			}
			if best == -1 || member.Used < members[best].Used {
				best = i
			}
		}
		if best == -1 {
			return 0, cursor, false
		}
		return best, cursor, true
	}
	start := cursor % n
	if start < 0 {
		start += n
	}
	for step := 0; step < n; step++ {
		i := (start + step) % n
		if members[i].Healthy {
			return i, i + 1, true
		}
	}
	return 0, cursor, false
}
