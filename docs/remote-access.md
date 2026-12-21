# Remote access

Spiffa answers on the machine it runs on, and nowhere else, until you turn remote access on. Then you review from your
other devices too, such as a phone or a laptop: each one gets in once you have paired it, and no other.

## The quick way

1. On the machine Spiffa runs on, open **Devices** in Spiffa and press **Turn on remote access**.
2. After a few seconds there is a code. Scan it with the camera of the other device.
3. Give the device a name and press **Pair this device**.

You need no account and no settings. In a terminal, `spiffa pair` asks and does the same.

What happens: your machine is not reachable from outside by itself, so Spiffa borrows an address on the internet from
Cloudflare, a company that runs a large network there. Cloudflare passes on what your devices ask and what Spiffa
answers, which it calls a *quick tunnel*. The address is a random one, and it changes whenever your machine restarts.
Then you scan a new code.

If you want an address that stays, or nobody in between, see [three ways in](#three-ways-in).

## Is it safe?

- **The address alone is worth nothing.** Whoever finds it gets the pairing screen, and nothing behind it.
- **A code lets one device in.** It works once, for 10 minutes. Keep it to yourself: whoever uses it first is in.
- **A paired device can do nearly everything you can in Spiffa.** It reads everything, comments and approves, archives
  assets and deletes the files of their versions. It also allows what projects and agents ask for. A project's settings
  can have commands of that project run on this machine, and widen the folders that your agents publish from. So pair
  only devices that are yours.
- **Some things need this machine itself.** A paired device cannot pair or revoke devices, see or make your agents'
  tokens, turn remote access on or off, or stop Spiffa. Nor can it publish a file by its path on this machine, or open a
  code review.
- **A lost device is shut out at once.** Press **Revoke** beside it in Devices.
- **Cloudflare can read what passes through it**, as it is the one your devices talk to. With the two other ways it does
  not have to.
- **Your agents stay on your machine.** No agent gets in from outside, paired or not.

While remote access is on, every page of Spiffa on your machine has a dot on the device icon at the top.

## Who may turn it on

You, on the machine Spiffa runs on. Paired devices are refused, and so are agents that say who they are, as those that
you connected to Spiffa do.

There is a limit to know. Every program on this machine that does not say that it is an agent counts as you, as your
browser does. That includes a command that an agent runs without saying so. Such a program could turn remote access on.
The dot and Devices show it when that happens.

## Turning it off

Press **Turn off remote access** in Devices, or run `spiffa remote off`. Every paired device is cut off at once, and the
address is gone, with every code that was still open. If something of it does not end, or may still run, Devices says so
and tries again when you ask. Nobody gets in meanwhile.

`url` and `direct` (below) are turned off with `spiffa install --remote off`.

`spiffa stop` ends the tunnel together with Spiffa, and the next start makes a new one at a new address; `spiffa stop
--keep-tunnel`, which the Windows app's installer runs for an update, leaves it up. Where a service
of your system runs the tunnel, `spiffa stop` leaves it, and says how to end it.

## When a device must pair again

- After your machine restarts, with the quick tunnel: the address is a new one, and a device gets in only at the address
  it paired on. Devices then shows the old pairings as revoked.
- After you turned remote access off and on again, for the same reason.
- After you revoked it, or when it has not been used for 60 days.

With `url` and `direct` the address stays, and so do the pairings.

## Three ways in

One way is on at a time. The button sets up the first. The other two are for those who want an address that stays, or
nobody in between. You set them up in a terminal, and Devices then leaves them alone.

| Way | Who can read what passes | Does the address stay? | What is open to others | What you need |
|---|---|---|---|---|
| `quick-tunnel`, the button | Cloudflare | no, each device pairs again after a restart | a random address on the internet | nothing |
| `url`, [your own front door](#your-own-front-door) | whoever runs the front door | yes | what your front door opens | an HTTPS address of yours that leads to Spiffa |
| `direct`, [over your own network](#directly-over-your-own-network), with a certificate your devices trust | nobody | yes | one port of this machine | that certificate |
| `direct` with Spiffa's own certificate | nobody who only listens, but see [the warning](#spiffas-own-certificate) | yes | one port of this machine | to accept a warning once on each device |

Cloudflare means its quick tunnels for testing: it promises no uptime, and lets at most 200 requests through at a time.
For one person's reviews that is plenty.

## Your own front door

A front door is a program on this machine that has an HTTPS address and passes on to Spiffa what comes in there.
Tailscale, Caddy, nginx and a named Cloudflare tunnel can all be one.

1. Set up the front door, as below, so that it leads to `http://127.0.0.1:7532`.
2. Tell Spiffa its address, with this line in the file `spiffa.env` in Spiffa's home. That is the folder `.spiffa` in
   your own home folder, unless you moved it.

   ```
   SPIFFA_REMOTE_URL=https://spiffa.example.com
   ```
3. Run `spiffa install --remote url`, with the other options you installed Spiffa with.
4. Open Devices and press **Pair a device**.

Five rules for every front door:

- **Lead it to port 7532, never to 7531.** 7531 is for this machine alone: whoever reaches it is taken for you, with no
  pairing. Spiffa refuses there what tells that it came through a front door, but a plain front door does not tell, and
  Spiffa cannot know. So the port is what protects you.
- **Pass on the name the visitor asked for** (the `Host` header). Spiffa answers to the name in `SPIFFA_REMOTE_URL`
  alone, and says "bad host" to any other.
- **Pass on the visitor's address** at the end of `X-Forwarded-For`. Spiffa limits how often each visitor may try wrong
  codes. Without the address, all visitors count as one.
- **Send who comes by `http://` on to `https://`.** Spiffa sees only the front door, and cannot tell the two apart. Over
  `http://` anyone on the way could read and change what passes. Caddy does this by itself, and Tailscale opens no
  `http://` address. For a named Cloudflare tunnel, turn on **Always Use HTTPS** for your domain at Cloudflare.
- **Give Spiffa a name of its own**, such as `spiffa.example.com`, with nothing else at that name on another port. A
  browser sends what it keeps for a name to every port there, so another service would get your device's key to Spiffa.
  This holds for direct access too.

### Tailscale

Tailscale puts your own devices into a private network, wherever they are. Only they reach the address. Each device
needs the Tailscale app, signed in to your account. In Tailscale's admin console, on the DNS page, turn on **MagicDNS**
and **HTTPS Certificates** first. Your machine's name is then published in the public list of certificates. Then:

```
tailscale serve --bg http://127.0.0.1:7532
```

Your address is `https://<machine>.<tailnet>.ts.net`, which `tailscale serve status` shows. `tailscale serve reset`
takes it away, with everything else it serves.

This address is your machine's own name, not one for Spiffa alone. So let no other service answer at it, on any port,
that you would not trust with your devices' keys to Spiffa.

### Caddy

Caddy gets and renews a certificate by itself. For a name of yours that leads to this machine, with ports 80 and 443
open from the internet, this is the whole `Caddyfile`:

```
spiffa.example.com {
	reverse_proxy 127.0.0.1:7532
}
```

On your own network alone, add the line `tls internal`. Caddy then makes the certificate itself, and each device has to
trust Caddy's root certificate, `pki/authorities/local/root.crt` in Caddy's data folder: install it there as
[below](#a-certificate-of-your-own). Never give away `root.key` beside it: who has that can pretend to be any website to
your devices.

### nginx

```
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 80;
    server_name spiffa.example.com;
    return 301 https://$host$request_uri;
}

server {
    listen 443 ssl;
    server_name spiffa.example.com;
    ssl_certificate     /path/to/spiffa.crt;
    ssl_certificate_key /path/to/spiffa.key;

    client_max_body_size 64m;

    location / {
        proxy_pass http://127.0.0.1:7532;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
    }
}
```

Keep each of these lines. Without `Host`, every visitor gets "bad host". Without `X-Forwarded-For`, a visitor chooses
the address Spiffa counts it by. Without `client_max_body_size`, nginx refuses files over 1 MB. Without the `Upgrade`
lines, new comments show only every few seconds.

### A named Cloudflare tunnel

This is the quick tunnel with a name that stays. You need an account with Cloudflare and a domain there, and its program
`cloudflared` ([how to get it](#when-the-download-is-blocked)). Cloudflare can read what passes, as with the button.

```
cloudflared tunnel login
cloudflared tunnel create spiffa
cloudflared tunnel route dns spiffa spiffa.example.com
```

The second command prints the tunnel's id and the file with its key. Put them into `config.yml` in the folder
`.cloudflared` of your home:

```
tunnel: <the tunnel's id>
credentials-file: <the file with its key>
url: http://127.0.0.1:7532
```

`cloudflared tunnel run spiffa` then runs it. It has to keep running, so make it a service, as Cloudflare's
documentation says. With Cloudflare Access you can also have visitors log in before they get to see the pairing screen.

## Directly, over your own network

Your devices open Spiffa on this machine itself, with nobody in between. That works where they reach this machine: on
your own Wi-Fi or a VPN.

1. Put the address and port that Spiffa is to answer on into `spiffa.env` in Spiffa's home:

   ```
   SPIFFA_REMOTE_LISTEN=<this machine's address>:7533
   ```

   If you do not know the address, leave the line out: the next command then stops, and lists this machine's addresses.
   Have your router give the machine the same address every time. When it changes, Spiffa cannot be reached until you
   change the line too.
2. Run `spiffa install --remote direct`, with the other options you installed Spiffa with.
3. [Let the port through the firewall](#firewalls).
4. Open Devices and press **Pair a device**.

Spiffa answers there over HTTPS only. For that it needs a certificate, which tells your devices that it is really Spiffa
they talk to.

Let no other service answer at the address or name that your devices open, on any port: a browser sends what it keeps
for Spiffa to every port there.

### Spiffa's own certificate

Without other settings Spiffa makes a certificate of its own. No device knows it, so each one's browser warns you once.
Open Devices on your machine, compare the fingerprint there with the one the browser shows for the certificate, and
accept it only when they are the same.

The comparison matters. Somebody else on the same network could put a machine of theirs in between, with a certificate
of theirs, and would get the code as you pair. So use this on your own network only, never on a public one.

Some parts of Spiffa may work differently. Browsers built on Chromium, such as Chrome, do not keep Spiffa's page on the
device over such a certificate, so it opens only while Spiffa answers. A browser may also refuse the connection that
brings new comments at once: they then come every 4 seconds. Pairing, comments and uploads work the same.

### A certificate of your own

With a certificate that your devices trust there is no warning. Name its two files in `spiffa.env`, then run `spiffa
install --remote direct` again:

```
SPIFFA_REMOTE_CERT=/path/to/spiffa.crt
SPIFFA_REMOTE_KEY=/path/to/spiffa.key
```

Keep `spiffa.key` to yourself, so that no other user of this machine can read it: `chmod 600 spiffa.key` on Linux and
macOS. Who has it can pretend to be Spiffa to your devices. `spiffa doctor` says when everybody here can read it.

When the certificate is for a name, not for the address, add `SPIFFA_REMOTE_URL=https://<the name>:7533`. Spiffa reads
the files again by itself within 10 seconds of a change, so a renewed certificate needs no restart.

**mkcert** makes a certificate for your own devices:

```
mkcert -install
mkcert -cert-file spiffa.crt -key-file spiffa.key <this machine's address>
```

Each other device has to trust mkcert's root certificate. It is the file `rootCA.pem` in the folder that `mkcert
-CAROOT` prints. Never give away `rootCA-key.pem` beside it: who has that can pretend to be any website to your devices.

- On an iPhone or iPad, send the file there, by AirDrop or e-mail, and install it as a profile. Then turn it on in
  Settings › General › About › Certificate Trust Settings.
- On Android, search the settings for **Install a certificate** and choose **CA certificate**.

**Tailscale** has certificates that every browser trusts for the machines in your private network, when **HTTPS
Certificates** is on. One lasts 90 days: run the command again before that.

```
tailscale cert --cert-file spiffa.crt --key-file spiffa.key <machine>.<tailnet>.ts.net
```

**Let's Encrypt** gives free certificates for a name of yours, to a program called an ACME client, such as Certbot. This
machine need not be reachable from the internet when the client proves the name by a DNS record (the DNS-01 challenge).
There are also certificates for public IP addresses, for about 6 days each, with the profile `shortlived`. Have the
client copy the files, after each renewal, to where Spiffa may read them.

### Firewalls

Direct access needs the port open on this machine. The other two ways need nothing here.

- **Linux**: `<your network>` is written such as `192.0.2.0/24`. With ufw:

  ```
  sudo ufw allow from <your network> to any port 7533 proto tcp
  ```

  With firewalld:

  ```
  sudo firewall-cmd --permanent --add-rich-rule='rule family="ipv4" source address="<your network>" port port="7533" protocol="tcp" accept'
  sudo firewall-cmd --reload
  ```
- **macOS** asks whether `spiffa` may accept incoming connections, when its firewall is on. Press **Allow**.
- **Windows** may ask the same. Allow it on private networks only. If it does not ask, run this in PowerShell as
  administrator:

  ```
  New-NetFirewallRule -DisplayName "Spiffa remote access" -Direction Inbound -Protocol TCP -LocalPort 7533 -Action Allow -Profile Private
  ```

To come in from outside your network, use Tailscale or a front door. You could also have your router forward a port to
this machine, but then everyone on the internet reaches Spiffa's pairing screen, and only the pairing keeps them out. Do
that with a certificate your devices trust, never with Spiffa's own.

### WSL 2

This is about Linux inside Windows. The button and a front door work there as everywhere. Direct access does not at
first, because other devices cannot reach a program in WSL. Spiffa never changes that by itself. On Windows 11 (22H2 or
later):

1. Put this into the file `.wslconfig` in your Windows user folder:

   ```
   [wsl2]
   networkingMode=mirrored
   ```
2. Run `wsl --shutdown`, which ends everything that runs in WSL, and start WSL again. `wslinfo --networking-mode` then
   says `mirrored`.
3. Let the port through, in PowerShell as administrator. `-Profiles Private` keeps it shut on public networks; Windows
   knows it since an update of 22H2, build 22621.2352. Update Windows if it does not.

   ```
   New-NetFirewallHyperVRule -Name "Spiffa" -DisplayName "Spiffa remote access" -Direction Inbound -VMCreatorId '{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}' -Protocol TCP -LocalPorts 7533 -Profiles Private
   ```

## Settings

These are lines in `spiffa.env` in Spiffa's home. `spiffa install --remote` writes the first, and those that you give it
in the environment. Only what is in this file counts when an agent starts Spiffa.

| Setting | For | What it is |
|---|---|---|
| `SPIFFA_REMOTE` | | the way in: `off` (as it is at first), `quick-tunnel`, `url` or `direct` |
| `SPIFFA_REMOTE_LISTEN` | every way | the address and port on this machine where devices come in: `127.0.0.1:7532`, except for `direct`, where you give it. `0.0.0.0` stands for every address of this machine |
| `SPIFFA_REMOTE_URL` | `url`, `direct` | the `https://` address your devices open. `url` needs it, and so does `direct` on `0.0.0.0` or with a certificate for a name |
| `SPIFFA_REMOTE_CERT`, `SPIFFA_REMOTE_KEY` | `direct` | the files of your own certificate and its key: both, or neither for Spiffa's own |
| `SPIFFA_TUNNEL_METRICS` | `quick-tunnel` | where `cloudflared` tells its address on this machine: `http://127.0.0.1:20242` |
| `SPIFFA_CLOUDFLARED` | `quick-tunnel` | the path of your own `cloudflared`, if Spiffa does not find it |

After you change one by hand, run `spiffa stop` and `spiffa start`. `spiffa status` says how remote access is, and
`spiffa doctor` what is wrong with it.

## When it does not work

Devices says what happened. The small line under it is for whoever helps you.

### This machine seems to be offline

Connect it to the internet and press **Try again**.

### Cloudflare is giving out no new addresses

Cloudflare limits how many quick tunnels it gives out, and refuses for a while. Wait a few minutes and press **Try
again**. With an address that stays this never happens: see [three ways in](#three-ways-in).

### When the download is blocked

Spiffa downloads Cloudflare's program, `cloudflared`, from github.com when this machine has none. When that fails, get
it another way, and press **Try again**:

- on macOS, `brew install cloudflared`; on Windows, `winget install --id Cloudflare.cloudflared`;
- on Linux, download the file for your machine from <https://github.com/cloudflare/cloudflared/releases>, on another
  network if need be, save it as `~/.local/bin/cloudflared` and run `chmod +x ~/.local/bin/cloudflared`.

If Spiffa does not find it, name it in `spiffa.env` in Spiffa's home, as `SPIFFA_CLOUDFLARED=/path/to/cloudflared`.

### When the network blocks the tunnel

The tunnel needs a way out to Cloudflare: to `api.trycloudflare.com` over HTTPS, and to port 7844. Networks of companies
and schools often block that. Try another network, or [another way in](#three-ways-in).

### When another program is in the way

Remote access uses two ports of this machine that no other program may have: 7532, which devices come in by, and 20242,
where `cloudflared` tells its address. Often it is a `cloudflared` you started by hand, or a second Spiffa, whose tunnel
this one then finds in place of its own. Stop it, or give this Spiffa other ports in `spiffa.env` in its home:

```
SPIFFA_REMOTE_LISTEN=127.0.0.1:7542
SPIFFA_TUNNEL_METRICS=http://127.0.0.1:20252
```

Then press **Try again**.

### Spiffa cannot read a line of its settings

Devices and the terminal say which line of `spiffa.env` it is. Each line is `NAME=VALUE`, where the name begins with
`SPIFFA_`, or begins with `#`. Turning remote access off and `spiffa stop` work all the same. Mend the line before you
turn it on or start Spiffa again.

### The device finds no such address

Spiffa shows the code only once its address can be found, but not every network hears of a new address at the same time.
Wait a minute and scan it again; or try the device's mobile connection in place of Wi-Fi.

### The device says "bad host"

Your front door asks Spiffa for another name than the one in `SPIFFA_REMOTE_URL`. Spiffa's log has both names (`spiffa
status` says where the log is). Have the front door pass on the name the visitor asked for, the `Host` header, or
correct the setting.

### A device cannot connect directly

- Open the address with `https://`, and with the port. Spiffa answers nothing else.
- The address may have changed: compare it with `SPIFFA_REMOTE_LISTEN`. When Spiffa cannot take the address, Devices and
  `spiffa status` say so. It tries again every 30 seconds.
- The [firewall](#firewalls) may hold the port shut, and many guest networks keep devices from each other.

### Too many pairing attempts

Somebody tried wrong codes, more than 10 a minute. Wait a minute, and scan the code that is on the screen now. A right
code always works, whoever else is trying.

### After an update from a version before 0.3.0

Spiffa keeps the quick tunnel that your earlier version set up, and its address, so your devices stay paired. But that
tunnel still reads the settings of your own `cloudflared`, if you have any in `.cloudflared` in your home, and they can
lead it astray. To get one that does not, turn remote access off and on once in Devices, then pair each device again.
