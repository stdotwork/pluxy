package core

import (
	"log"

	"github.com/stdotwork/pluxy/management"
)

func (c *Core) publishClientChanged(client management.SetupClient) {
	if !c.events.Listening() {
		return
	}
	changed := management.ClientChanged{ID: client.ID, Name: client.Name, State: client.State,
		ConnectedByPluxy: client.ConnectedByPluxy, AgentTools: client.AgentTools}
	if client.Update != nil {
		changed.Update = client.Update.State
	}
	if err := c.events.Publish(management.EventClientChanged, changed); err != nil {
		log.Printf("events: %v", err)
	}
}
