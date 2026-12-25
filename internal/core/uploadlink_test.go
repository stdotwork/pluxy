package core

import (
	"testing"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestAFullUploadLinkIsANotification(t *testing.T) {
	c := startRulesCore(t).core
	c.uploadLinkFull(management.UploadLink{Requests: 7, BytesPerSecond: 400_000, Notice: "Your upload link is full: 7 requests are still uploading"})
	kept := c.Notifications()
	if len(kept) != 1 || kept[0].Title != "Your upload link is full" || kept[0].Body != "7 requests are still uploading" || kept[0].Tone != protocol.ToneWarn {
		t.Fatalf("notifications = %+v", kept)
	}
}
