package core

import (
	"encoding/json"
	"log"
	"reflect"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/buildinfo"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
)

func configSections(old, cur *server.Config) []string {
	var sections []string
	ov, cv := reflect.ValueOf(old).Elem(), reflect.ValueOf(cur).Elem()
	t := ov.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !f.IsExported() || name == "" || name == "-" {
			continue
		}
		a, errA := json.Marshal(ov.Field(i).Interface())
		b, errB := json.Marshal(cv.Field(i).Interface())
		if errA != nil || errB != nil || !slices.Equal(a, b) {
			sections = append(sections, name)
		}
	}
	slices.Sort(sections)
	return sections
}

func (c *Core) publishConfigChange(next, prev *snapshot, why string) {
	if prev == nil || !c.events.Listening() {
		return
	}
	sections := configSections(prev.Config, next.Config)
	if len(sections) == 0 {
		return
	}
	if err := c.events.Publish(management.EventConfigChanged, management.ConfigChanged{Revision: next.revision, Sections: sections, Reason: why}); err != nil {
		log.Printf("events: %v", err)
	}
}

func (c *Core) publishCoreStarted(reason string) {
	if !c.events.Listening() {
		return
	}
	version, _, _ := buildinfo.Get()
	started := management.CoreStarted{Version: version, Revision: c.cur.Load().revision, Reason: reason}
	if err := c.events.Publish(management.EventCoreStarted, started); err != nil {
		log.Printf("events: %v", err)
	}
}
