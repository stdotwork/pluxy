package core

import (
	"log"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func (c *Core) uploadLinkFull(link management.UploadLink) {
	log.Print(link.Notice)
	title, body, _ := strings.Cut(link.Notice, ": ")
	c.calls.notes.add(management.Notification{Package: "pluxy", PackageTitle: "pluxy", Title: title, Body: body, Tone: protocol.ToneWarn, At: time.Now().UTC()},
		func(n management.Notification) {
			if err := c.events.Publish(management.EventNotification, n); err != nil {
				log.Printf("events: %v", err)
			}
		})
}
