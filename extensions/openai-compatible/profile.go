package main

import (
	"net/url"
	"strings"
)

type profile struct {
	host       string
	valid      bool
	google     bool
	reportsUSD bool
	openRouter bool
	projects   []string
}

func (s settings) profile() profile { return profileOf(s.BaseURL) }

func (p profile) name() string { return strings.ToLower(p.host) }

func (p profile) reasoningTag() string {
	if p.openRouter {
		return "openrouter"
	}
	return ""
}

func profileOf(baseURL string) profile {
	raw := strings.TrimSpace(baseURL)
	u, err := url.Parse(raw)
	var p profile
	if err == nil {
		p.host = u.Hostname()
		p.valid = u.Host != ""
	}
	if !strings.Contains(raw, "://") {
		u, err = url.Parse("https://" + raw)
	}
	if err != nil {
		return p
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	p.openRouter = host == "openrouter.ai"
	p.reportsUSD = p.openRouter
	if host != "googleapis.com" && !strings.HasSuffix(host, ".googleapis.com") {
		return p
	}
	p.google = true
	parts := strings.Split(u.Path, "/")
	escapedParts := strings.Split(u.EscapedPath(), "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "projects" && parts[i+1] != "" {
			decoded := parts[i+1]
			p.projects = []string{decoded}
			if i+1 < len(escapedParts) && escapedParts[i+1] != "" && escapedParts[i+1] != decoded {
				p.projects = append(p.projects, escapedParts[i+1])
			}
			break
		}
	}
	return p
}
