package link

import "github.com/stdotwork/pluxy/management"

func (n *Node) Reconnect(revision string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if revision == "" || revision != n.switchRevisionLocked() || n.ctx.Err() != nil {
		return false
	}
	if n.connection == management.ConnectionOffline {
		n.Nudge()
	}
	return true
}
