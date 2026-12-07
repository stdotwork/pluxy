import { expect, test } from "bun:test";
import { validProxy } from "../kit/loginProxy";

test("a proxy address is one core takes: http, https, socks5 or socks5h with nothing after the port, or direct", () => {
  for (const good of [
    "",
    "   ",
    "direct",
    " NONE ",
    "http://127.0.0.1:3128",
    "https://proxy.example",
    "socks5://127.0.0.1:1080",
    "socks5h://user:p%40ss@proxy:1080",
    "HTTP://proxy:8080/",
    "http://user@proxy:8080",
    "http://a@b@proxy:8080",
    "socks5://[::1]:1080",
    "socks5://[fe80::1%25eth0]:1080",
    "socks5://[fe80::1%25eth0%41]:1080",
    "socks5://user:pw@[fe80::1%25en0]/",
    "http://proxy:65535",
  ])
    expect([good, validProxy(good)]).toEqual([good, true]);
  for (const bad of [
    "127.0.0.1:1080",
    "localhost",
    "ftp://proxy:21",
    "socks4://proxy:1080",
    "http:proxy",
    "http://",
    "http://:8080",
    "http://user:pass@",
    "http://proxy:0",
    "http://proxy:65536",
    "http://proxy:port",
    "http://proxy:8080/path",
    "http://proxy:8080?a=1",
    "http://proxy:8080#part",
    "http://pro xy:8080",
    "http://user:pa ss@proxy:8080",
    "http://user:pa#ss@proxy:8080",
    "http://user:100%@proxy:8080",
    "none://proxy",
    "socks5://[fe80::1%eth0]:1080",
    "socks5://[fe80::1%25]:1080",
    "socks5://[fe80::1%25eth0%4]:1080",
    "socks5://[fe80::1%25et h0]:1080",
  ])
    expect([bad, validProxy(bad)]).toEqual([bad, false]);
});
