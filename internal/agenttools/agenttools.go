package agenttools

import "slices"

const Server = "pluxy"

type Tool struct {
	Name     string
	ReadOnly bool
	Remote   bool
}

var Tools = []Tool{
	{Name: "recommend_model", ReadOnly: true, Remote: true},
	{Name: "last_failure", ReadOnly: true, Remote: true},
	{Name: "status", ReadOnly: true, Remote: true},
	{Name: "quota", ReadOnly: true, Remote: true},
	{Name: "refresh_quota", ReadOnly: true, Remote: true},
	{Name: "models", ReadOnly: true, Remote: true},
	{Name: "route", ReadOnly: true, Remote: true},
	{Name: "recent_requests", ReadOnly: true, Remote: true},
	{Name: "request_detail", ReadOnly: true, Remote: true},
	{Name: "clients", ReadOnly: true},
	{Name: "set_client_model"},
	{Name: "pin_session"},
	{Name: "unpin_session"},
	{Name: "pause_account"},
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

func Remote() []string {
	var names []string
	for _, t := range Tools {
		if t.Remote {
			names = append(names, t.Name)
		}
	}
	return names
}

func IsRemote(name string) bool {
	return slices.Contains(Remote(), name)
}
