# Use pluxy from a phone or another computer

A new pluxy answers only on its own computer. This page covers opening it to your network or
tailnet, HTTPS, and running it behind a reverse proxy. To share your accounts with a pluxy on each
computer instead, [link devices](devices.md).

## Set up another device

On the computer running pluxy, open **Settings → Access** in the panel or desktop app.
From a terminal, `pluxy network setup` opens the same guide in your browser.
Keep its sign-in link on this computer.

1. Choose **My phone** to manage pluxy, or **Another computer** to connect a coding tool.
2. Choose **Local network** for devices on the same trusted network, or **Tailscale** to
   connect from elsewhere. Opening network access lets every network this computer
   joins reach pluxy. Tailscale can leave the local listener private.
3. Follow the prompt to open access or share. For a phone, **Allow remote sign-in**
   lets anyone who can reach pluxy at *any* address manage it with the management key.
   Without HTTPS, keys and requests on your home network travel in plain text.
4. On a phone, scan the code with the camera. It contains the address and a check
   number, never a key. Sign in with the management key. Look for **Remote sign-in
   confirmed** on the phone and the device type in place of the code on the computer.
   Choose **Connect another phone** to show a fresh code. If the computer
   has several addresses, **Try another address** changes the code.
   For a [coding tool](coding-tools.md#set-up-a-tool-by-hand), use the server address and
   a client key. Send a request and check **Requests** here.

If the page won’t open, wake the computer, check both devices are on the same network
and check its firewall allows pluxy on your private network. Guest Wi-Fi may isolate devices.

To undo, turn off the switches you enabled in **Access**. **Let other computers manage pluxy**
controls remote sign-in across all networks. **Open to other computers** controls direct
network access. **Share on your tailnet** controls Tailscale sharing separately.

`pluxy network` shows the addresses other computers can use, and what to change when there are none.

## Keep the panel on your phone

Open the panel over HTTPS. In Safari on iPhone choose **Share → Add to Home Screen**.
In Chrome on Android choose **Install app** or **Add to Home screen** in the menu.
Plain HTTP on home Wi-Fi may only give you a bookmark. Use a private device with
a screen lock if you choose to stay signed in.

The app opens on Overview. Check which accounts need attention, what’s running and
today’s usage. On phones that support app shortcuts, hold the icon to jump to
Accounts, Usage or Requests.

When pluxy stops answering, **Offline** replaces the live indicator. The numbers on
screen may be old. After the first online visit over HTTPS, opening the panel
without a connection shows **Try again**. The offline page stores no accounts,
requests or replies.

## See who signed in

Open **Settings → Access → Signed-in browsers**. Each entry shows the device type
reported by the browser, the address it signed in from, when it signed in and its
last contact. A proxy can hide the address. People use the same management key,
so a device name cannot tell you which person signed in.

Choose **Sign out** to end that session, including other tabs sharing it.
The server stops access immediately. An open panel returns to sign-in on its
next check, usually within 15 seconds. A sleeping or offline tab has to reconnect
first. If someone else knows your key, replace it under **Signing in**. **Failed sign-ins** shows the
last 20 refused attempts since startup. The CLI equivalents are `pluxy panel sessions`
and `pluxy panel sign-out <id>`.

A tab keeps a session for up to 12 hours. **Remember on this device** keeps one
for up to 30 days. Sessions carry on when pluxy restarts or updates. Replacing the
management key ends all of them, also when you change it in the settings file while
pluxy is stopped.
Closing the browser can leave a session in the list until it expires.

## On your local network

```bash
pluxy settings set listen=0.0.0.0:7589
```

pluxy moves to the new address at once and lists the coding tools to connect again
(`pluxy tool connect --all`). Tools on other computers then use `http://<this computer>:7589` with a
[client key](coding-tools.md#set-up-a-tool-by-hand). On Windows, a change that keeps the port waits
for `pluxy restart`.

The panel and the `pluxy` commands still work only on core's own computer. To manage pluxy from
another one, with the management key:

```bash
pluxy settings set management_allow_remote=true
```

Plain `http` can be read by anyone on the network. On a network you do not trust, use one of the ways
below.

In the panel, both are switches under **Settings, Access**: **Open to other computers** and **Let other
computers manage pluxy**.

## Over SSH

On a server without a screen, run this in the SSH session:

```bash
pluxy open
```

It prints an `ssh -L` command to run on the computer you sit at, then a link that opens the panel in the
browser there, signed in. While that command runs, apps on your computer can use pluxy at the same
address too, with a client key. Nothing is opened to the network.

## Through Tailscale

```bash
pluxy network share tailscale
```

This shares pluxy on your tailnet with `tailscale serve`, while it keeps listening only on its own
computer. It uses HTTPS when your tailnet has certificates, prints the address, and lasts across
restarts until `pluxy network unshare tailscale`. It never uses Funnel. Tailscale must be running and
signed in with MagicDNS on; when something is missing, the command says what.

The share stays while core is stopped, and passes calls to whatever program then listens on core's
port. `pluxy uninstall` ends it too.

To make devices link through it, see [Your home and its devices](devices.md).

## With your own certificate

```bash
pluxy settings set tls.cert=/path/fullchain.pem tls.key=/path/key.pem tls.enable=true
pluxy restart
```

Core answers over `http` until it has restarted. It picks up a renewed certificate in the same files
without a restart.

## Behind a reverse proxy

Use a dedicated HTTPS hostname, such as `pluxy.example.com`. Keep pluxy listening
on `127.0.0.1:7589` when the proxy runs on the same computer. These examples
assume both programs share the same network namespace. In separate containers
use the service address on a private network and trust only the proxy’s address.

The hostname serves **the whole product**, including the coding APIs and the
panel. Restrict who can reach it at the proxy or in your VPN. Keep remote
management off if only tools need access. Don’t put a browser login in front of
a route your tools need unless they also support that login.

### Before you enable sign-in

1. Choose one configuration below. Replace the example name, address and
   certificate paths. Forward the whole site from `/`, preserving the paths,
   the `Authorization` header, upgrades and streamed responses. Never cache API
   responses. Keep compression or buffering rules that delay events off these routes.
2. Check from a different device with remote management off. The panel should
   explain that management is limited to the computer running pluxy. A proxy on
   that computer **must** add a forwarding header or every caller can appear local.
   A raw TCP forward such as `ssh -L` or `tailscale serve --tcp` cannot do this.
3. Trust the immediate proxy so sign-in history and wrong-key limits use the
   visitor’s address. The examples use a single proxy on loopback. Only trust
   it if it sets the client address itself. The command replaces the trust list,
   so preserve any existing entries you still need.

```bash
pluxy settings set trusted_proxies=127.0.0.1
```

Do not trust loopback when Tailscale on this computer passes raw connections
to pluxy through userspace networking or `tailscale serve --tcp`. A tailnet device
could then claim any address. `pluxy network share tailscale` needs no entry.

For the panel, turn on **Let other computers manage pluxy** in **Settings → Access**
once HTTPS and the access rules are in place. This applies to every route to core.

### Caddy

In your Caddyfile, let Caddy handle HTTPS and forwarding headers. Flush responses
as they arrive so the panel’s live events and coding-tool replies aren’t held back.

```caddyfile
pluxy.example.com {
    reverse_proxy 127.0.0.1:7589 {
        flush_interval -1
    }
}
```

### nginx

Put the map in the `http` block and the location in your HTTPS server.
For a single internet-facing proxy, overwrite any client-supplied address.

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    '' close;
}

server {
    listen 443 ssl;
    server_name pluxy.example.com;
    ssl_certificate /etc/nginx/fullchain.pem;
    ssl_certificate_key /etc/nginx/key.pem;

    location / {
        proxy_pass http://127.0.0.1:7589;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 1h;
    }
}
```

### Traefik

Use this dynamic configuration with the file provider, an existing `websecure`
entry point and a certificate for your hostname. Keep insecure forwarding-header
trust off. Leave the buffering middleware off this router.

```yaml
http:
  routers:
    pluxy:
      rule: Host(`pluxy.example.com`)
      entryPoints: [websecure]
      tls: {}
      service: pluxy
  services:
    pluxy:
      loadBalancer:
        responseForwarding:
          flushInterval: -1ms
        servers:
          - url: http://127.0.0.1:7589
```

### Cloudflare Tunnel

Protect the hostname with an access policy before publishing it. In a managed
tunnel point the hostname at `http://127.0.0.1:7589`. For a locally managed tunnel,
add this ingress rule before the catch-all. Keep one catch-all at the end.

```yaml
ingress:
  - hostname: pluxy.example.com
    service: http://127.0.0.1:7589
  - service: http_status:404
```

Bypass edge caching for the hostname. Keep the forwarded address chain intact.
pluxy uses `X-Forwarded-For` from trusted proxies. A Cloudflare Access sign-in
adds a separate check before pluxy’s management key. If a tool receives an
HTML login page, check its Access policy and service authentication.

### Check the result

- On another device, open `https://pluxy.example.com/panel/` and sign in with
  the management key. A local one-use link only works on the original computer.
- Check **Access → Signed-in browsers**. Find **This browser** and check its
  address. If every browser shows the proxy, check the trust list and forwarded
  addresses before relying on per-address limits.
- Leave Home open and send a streaming request from a tool. Look for activity
  without refreshing. If text arrives in a single burst, check buffering and
  caching on every hop. Check timeouts if long replies end early.
- Sign out and reload. The panel should ask for a key again.
- Extension pages need a separate origin. Configure
  [`extension_pages.url`](../reference/config.md#extension_pages) for their hostname.

The local checks used Caddy 2.11.9, nginx 1.30.9 and Traefik 3.6.25 over HTTPS.
They covered remote management off, sign-in, client addresses, live events,
streaming chat and sign-out. For Cloudflare, `cloudflared` validated the ingress
rules and a local proxy simulated the headers. Check the actual edge policy and
streaming on your own tunnel.

## Wrong keys

Five different wrong keys in a row from one address block it for 30 minutes, and the log names the
address. A tool that keeps sending one old key gets a 401 each time but blocks nobody.
[security.md](../internals/security.md#wrong-keys) has the exact rules.
