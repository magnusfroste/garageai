# Security for garage owners

What happens on your machine when you offer your GPU on GarageAI, in plain words: what the
connect command (GarageAI Door) installs, who can reach your machine, and what they can and cannot do.

## The short version

The plain-language version for operators is at https://www.garageai.eu/security ("Is it safe to share from my computer?"). This document is the technical one.

- Your machine makes one **outgoing** encrypted connection to GarageAI. You open **no ports on
  your router**, and nothing on your machine becomes reachable from the internet.
- Exactly **one party** can connect to your machine through that tunnel: the GarageAI gateway.
  Other garages cannot reach you, and you cannot reach them.
- The gateway can reach **one thing**: the port of your inference runtime (Ollama, LM Studio,
  vLLM and so on). It cannot reach your files, your other programs or other devices at home.
- You can leave at any time with one command, and the tunnel is gone.

## How it works

```
 Buyer ──HTTPS──▶ GarageAI gateway (EU) ══ encrypted tunnel ══▶ your runtime (one port)
                                                 ▲
                             your machine opened this tunnel, outwards
```

Since Door v0.4.2 the tunnel is Door's own: WireGuard, run inside the `garageai` program
(no network interface, no VPN client, no route on your machine). Door dials out to the
gateway's hub on UDP 51830, and inside that tunnel it accepts connections on one port and passes
them to your runtime on `127.0.0.1`. Your runtime keeps listening on localhost only. The tunnel
is keyed: only the hub's key is accepted, so nothing but the gateway can send anything through
it. Door does keep a UDP socket open for the tunnel, but WireGuard answers nothing it cannot
authenticate, so from the internet it looks like nothing at all. Because your machine is the one
that connects out, it works behind a home router, behind NAT, on a laptop that changes network.

## Why not port forwarding, ngrok or a personal VPN?

| | What it means for you |
|---|---|
| **Port forwarding on your router** | Your runtime is open to the whole internet. Ollama has no password, so anyone who finds the port can use your GPU. |
| **A public tunnel URL (ngrok and similar)** | Your runtime gets a public address that anyone with the link can call. Free addresses change or stop working, and then your garage is offline. |
| **A personal VPN account (Tailscale and similar)** | Works well for your own devices, but it is your private network. A marketplace needs a network where the buyer side can reach only one port on your machine and nothing else. |
| **GarageAI's mesh** | No public address exists. Only the gateway can reach the runtime port, and the connection is set up and kept alive for you. |

## What the connect command installs

The command installs **GarageAI Door**, one small program called `garageai`, and runs
`garageai connect`. Door is open source: read [`cli/`](../cli/README.md) before you run it.
The install downloads a build for your system and checks it against the release's checksum.
Door asks for your password once (`sudo`) because these things need administrator rights:

1. **The tunnel service** (`garageai tunnel`, a systemd service on Linux, a launchd daemon on
   macOS) that keeps the tunnel up and reconnects by itself after sleep or a network change. Its
   key is in `/etc/garageai/tunnel.key`, readable only by administrators, and never leaves the
   machine (only the public half is sent to GarageAI).
2. **A heartbeat service** (`garageai run`, every 5 minutes) that tells GarageAI which models your
   runtime serves and their context windows, and reports what `garageai doctor` finds (so support
   can see what you see). It sends your garage's name, the runtime type, the port, the model names
   and Door's own version. It does not send prompts, files or anything else. Its settings,
   including your garage's token, are in `/etc/garageai/bridge.json`, readable only by
   administrators (`bridge-public.json` holds the same without secrets, for doctor). The service
   runs its own copy of the program in a directory only root can write (`/Library/Application
   Support/GarageAI` on macOS, `/usr/local/lib/garageai` on Linux), never the file in your PATH,
   so nothing running as your user can change what runs as root.
3. **Progress reports.** While connecting, Door tells GarageAI which step it is on and, when
   a step fails, what it found on the machine: operating system, GPU, memory, which inference
   runtimes answer on which ports and addresses, firewall state. Never keys, prompts or command
   lines; file paths are reduced to file names.

Door does not change your router, firewall, Docker or other software. `garageai uninstall`
removes the services and Door's settings, and Runner's service when Door installed it.

### What runs as administrator, and what does not

What meets the network or reads what strangers write runs **without rights on your machine**, on
macOS and Linux (since Door v1.9.0). `ps -axo user,command | grep -i garageai` shows it:

| Process | Runs as | Why |
|---|---|---|
| `runner` (when Door installed it) | its own account, `_garageairunner` (macOS) or `garageai-runner` (Linux) | It reads buyers' prompts. It can write its own model folder and nothing else of yours; on Linux, systemd also hides home directories from it. |
| `garageai tunnel --network-half` | its own account, `_garageaitunnel` or `garageai-tunnel` | It holds the connection to the gateway and passes requests to the runtime. |
| `garageai tunnel` | administrator | Reads the power meter, and sends a heartbeat when you pause. Takes nothing from the network: only timings from the network half. |
| `garageai run` | administrator, for a moment every 5 minutes | The heartbeat, and updates of Door and Runner. |

The accounts have no password, no shell and no home, and are not in your user's group. When Door
moves an existing Runner off administrator rights it measures the speed before and after, and goes
back if Runner does not start or is clearly slower (it could not reach the GPU); the garage's page
then says so (`runner_runs_as_root`). On Windows, Runner and the tunnel still run as SYSTEM.

## What GarageAI can and cannot do on your machine

**Can:**

- **Send requests to your runtime's port** through the tunnel. In practice the gateway calls two
  things: the model list, and chat completions on behalf of buyers.
- **Update Door** (since v0.5.0). The portal names a version it has run on GarageAI's own
  garages first; Door fetches it from this repository's GitHub releases only (no other address
  is accepted, whatever the portal says), checks it against the release's checksums, runs it
  once, and only then replaces the service's copy. `garageai connect --no-auto-update` turns this
  off; `garageai update` does it by hand.
- **Fetch or remove models in Ollama** (since v0.6.0), when you add a model under My garages or
  let GarageAI choose. Only from Ollama's library or Hugging Face, one at a time, with 10 GB kept
  free on the disk; a model you installed yourself is never removed by Door. `garageai models`
  shows what was asked and what happened.

**Cannot:** log in to your machine, run commands, read your files, see your screen, reach other
ports, or reach other devices on your home network. Door runs nothing the portal sends: the
portal can only choose among the actions above, and each has its own limits in Door's code.

Two things you should know, because they follow from how runtimes work:

- **Only inference passes through the tunnel (since Door v0.6.2).** Door forwards the
  OpenAI-style inference paths (`/v1/chat/completions`, `/v1/models`, embeddings, the Anthropic
  and Responses variants), the read-only Ollama endpoints the health check uses, and `/metrics`.
  Ollama's management commands (pull, delete, create) and anything else on the port answer 403
  from Door itself and never reach the runtime. This is a property of your machine, not a
  promise about the gateway.
- **Your runtime stays on localhost.** Nothing on your home network, and nothing on the internet,
  can reach it through GarageAI.

## Security review

Door was reviewed on 2026-10-13 (an independent read of all of `cli/`, threat model: a
compromised portal, a local user on the machine, a network attacker, a buyer, and the operator's
own secrets). Fixed the same day (v0.6.1):

- The portal could name the address Door fetched updates from, and the checksums came from the
  same address: a compromised portal could have run anything as root on every garage. Now only
  this repository's GitHub releases are accepted.
- After an update, Door (as root) refreshed the `garageai` command in every user's `~/.local/bin`
  by following whatever was there, including a symlink a local user could have planted. It now
  touches only `/usr/local/bin/garageai`, and only when that file and directory are root's.
- As root, Door searched Homebrew's user-owned directories for tools such as `nvidia-smi`; a
  file planted there by anything running as your user would have run as root every 5 minutes.
  Root now only uses directories nobody else can write in.
- The runtime's API key was offered to any local port that answered "unauthorized"; now only to
  the configured runtime port, and it is no longer placed in the environment where child
  programs would inherit it. The NetBird setup key no longer appears on a command line.
- A link the portal sends is only opened in the browser when it is GarageAI's own https address.
- Portal addresses must be https; redirects to plain http are refused.
- Model fetches are limited to Ollama's library and Hugging Face.

Still open, in order: signing the release checksums with a key kept off GitHub (so a compromised
GitHub account cannot ship a release); running Runner and the tunnel without SYSTEM rights on
Windows. Closed since: the inference-only path filter (v0.6.2; v1.9.0 also refuses paths with `..`),
and Runner and the tunnel's network half without administrator rights on macOS and Linux (v1.9.0).
The findings and their status are tracked in docs/bridge.md.

## Other people's prompts run on your machine

When you sell inference, buyers' prompts are processed by your runtime. They exist in plain
text in your machine's memory while the model computes the answer; there is no way around
that. What you do with them is a matter of rules, not technology, so the rule is strict:

> **Operators must not log, store, read, forward or analyse buyers' prompts or responses.**
> This is part of the operator terms. A garage found doing so is removed from the
> marketplace and its account is closed. The only exception is GarageAI's own acceptance
> test and hourly probe, whose prompts are generated by the platform.

GarageAI cannot see from the gateway whether a runtime logs prompts, so this relies on you.
Buyers are told that prompts are processed on the operator's machine and are advised not to
send sensitive data to community garages; verified operators and a data-processing agreement
are the path for buyers who need more than that.

### Does my runtime log prompts?

By default, none of the supported runtimes write prompts to disk. Several can be switched
to do so with a flag; do not use those flags on a garage.

| Runtime | Default | Logs prompts when |
|---|---|---|
| vLLM | request id, token counts and latency only | `--enable-log-requests` (older: `--log-requests`) or `VLLM_LOGGING_LEVEL=DEBUG` |
| SGLang | request metadata only | `--log-requests` |
| Ollama | endpoint, status and timing only | not in normal operation; `OLLAMA_DEBUG=1` adds detail |
| llama.cpp (`llama-server`) | request metadata only | `--verbose` |
| LM Studio | nothing on disk; the app's developer log shows request content while open | the developer log is on screen |
| Unsloth, MLX, Lemonade | as the vLLM / llama.cpp server they wrap | same flags as the underlying server |

If you need request logging to debug your own setup, pause the garage in the portal first
and turn it off again before resuming.

## Checking and leaving

```bash
garageai doctor      # tunnel, runtime, heartbeat: what works and what to fix
garageai pause       # no buyers; the tunnel stays up
garageai uninstall   # off the market, then remove the services and Door's settings
```

A pause does not close the tunnel. How to turn the services off for a while, what uninstall leaves
on the disk and how to delete that too: [Taking a break, or
leaving](garage-troubleshooting.md#taking-a-break-or-leaving).

Stopping your runtime or shutting down the machine also takes your garage off the market
within minutes. Nothing breaks; it comes back when the runtime is up again.

## Reporting a problem

See [SECURITY.md](SECURITY.md) for how to report a vulnerability.
