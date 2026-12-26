# Use pluxy from a phone or another computer

A new pluxy answers only on its own computer. This page covers opening it to your network or
tailnet, HTTPS, and running it behind a reverse proxy. To share your accounts with a pluxy on each
computer instead, [link devices](devices.md).

## Set up another device

On the computer running pluxy, open **Settings → Access** in the panel or desktop app.
From a terminal, `pluxy network setup` opens the same guide in your browser.
Keep its sign-in link on this computer.

1. Choose **My phone** to manage pluxy, or **Another computer** to connect a coding tool.
2. Choose **Home network** for devices on the same trusted network, or **Tailscale** to
   connect from elsewhere. Opening network access lets every network this computer
   joins reach pluxy. Tailscale can leave the local listener private.
3. Follow the prompt to open access or share. For a phone, **Allow remote sign-in**
   lets anyone who can reach pluxy at *any* address manage it with the management key.
   Without HTTPS, keys and requests on your home network travel in plain text.
4. On a phone, scan the code with the camera. It contains only the address. Sign in
   with the management key and look for **Remote sign-in confirmed**. If the computer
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

The app opens on Home. Check which accounts need attention, what’s running and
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

Choose **Sign out** to end that session, including other tabs sharing it. If someone
else knows your key, replace it under **Signing in**. **Failed sign-ins** shows the
last 20 refused attempts since startup. The CLI equivalents are `pluxy panel sessions`
and `pluxy panel sign-out <id>`.

A tab keeps a session for up to 12 hours. **Remember on this device** keeps one
for up to 30 days. Restarting pluxy or replacing the management key ends sessions.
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

To make devices link through it, see [Home and devices](devices.md).

## With your own certificate

```bash
pluxy settings set tls.cert=/path/fullchain.pem tls.key=/path/key.pem tls.enable=true
pluxy restart
```

Core answers over `http` until it has restarted. It picks up a renewed certificate in the same files
without a restart.

## Behind a reverse proxy

pluxy treats calls that arrive from `127.0.0.1` without a forwarding header as calls from its own
computer. So a proxy on the same computer must add one, or everyone who reaches it looks local.
Apache, Caddy, Traefik, ngrok and Cloudflare add one by default. nginx and HAProxy do not:

```nginx
location / {
    proxy_pass http://127.0.0.1:7589;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;
}
```

Raw TCP forwards (`ssh -L`, `tailscale serve --tcp`) cannot add a header: everyone who can use one
counts as local.

List the proxy's address so pluxy sees each client's own address, which its lockout for wrong keys
counts by:

```bash
pluxy settings set trusted_proxies=127.0.0.1
```

Do not list `127.0.0.1` when Tailscale on the same computer passes raw connections to pluxy (userspace
networking, or `tailscale serve --tcp`): a tailnet device could then claim any address.
`pluxy network share tailscale` needs no entry.

The panel shows extension pages from a second port. When you open the panel by a name other than
`localhost`, give those pages an address of their own with
[`extension_pages.url`](../reference/config.md#extension_pages).

## Wrong keys

Five different wrong keys in a row from one address block it for 30 minutes, and the log names the
address. A tool that keeps sending one old key gets a 401 each time but blocks nobody.
[security.md](../internals/security.md#wrong-keys) has the exact rules.
