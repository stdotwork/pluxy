package agenttools

import "slices"

const Server = "pluxy"

type Tool struct {
	Name     string
	ReadOnly bool
}

var Tools = []Tool{
	{Name: "status", ReadOnly: true},
	{Name: "quota", ReadOnly: true},
	{Name: "refresh_quota", ReadOnly: true},
	{Name: "models", ReadOnly: true},
	{Name: "route", ReadOnly: true},
	{Name: "recent_requests", ReadOnly: true},
	{Name: "request_detail", ReadOnly: true},
	{Name: "clients", ReadOnly: true},
	{Name: "set_client_model"},
	{Name: "pin_session"},
	{Name: "unpin_session"},
}

func ReadOnly() []string {
	var names []string
	for _, t := range Tools {
		if t.ReadOnly {
			names = append(names, t.Name)
		}
	}
	return names
}

func IsReadOnly(name string) bool {
	return slices.Contains(ReadOnly(), name)
}
