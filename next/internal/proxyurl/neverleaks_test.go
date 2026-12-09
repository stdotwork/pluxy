package proxyurl

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/secretshapes"
)

func TestRedactAndCheckNeverShowUserinfo(t *testing.T) {
	secret := func(r *rand.Rand) string {
		if r.IntN(3) == 0 {
			return strconv.Itoa(1 + r.IntN(65535))
		}
		return secretshapes.RandomRun(r, 5+r.IntN(16))
	}
	secretshapes.NeverLeaks(t, secretshapes.Leaks{Seed: 15, Rounds: 1000, Secrets: 3, Secret: secret}, func(c secretshapes.LeakCase) []string {
		s := func(i int) string { return c.Secrets[i%len(c.Secrets)] }
		pick := func(options ...string) string { return options[c.Rand.IntN(len(options))] }
		pass := s(1) + pick("", "?"+s(2), "/"+s(2), "#"+s(2), ":"+s(2), "="+s(2))
		userinfo := pick(s(0)+":"+pass, s(0), ":"+pass, s(0)+":")
		scheme := pick("http://", "https://", "socks5://", "socks5h://", "ftp://", "")
		host := pick("proxy:3128", "proxy.example:1080", "[::1]:8443", "proxy:99999", "", "proxy:3128/", "proxy")
		in := scheme + userinfo + "@" + host
		out := []string{Redact(in), Redact(" " + in + " ")}
		if err := Check("proxy_url", in); err != nil {
			out = append(out, err.Error())
		}
		public := strings.NewReplacer(scheme, "", host, "", strings.TrimSuffix(host, "/"), "", "socks5", "",
			"has a port that is not a number from 1 to 65535", "")
		for i := range out {
			out[i] = public.Replace(out[i])
		}
		return out
	})
}
