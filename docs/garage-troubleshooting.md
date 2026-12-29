# Garage troubleshooting

What to do when `garageai doctor` (or the Operations Center's "From the garage" column, or the
garage page in the portal) reports a problem. One section per problem code, with what it means,
how to fix it, and what we learned getting real garages online. This is the knowledge base for
Door (GarageAI Door, called Bridge before v1.6.0; services, files and release tags keep the old
name): when a fix text in `cli/internal/profile/build.go` changes, change it here too, and the
other way round.

Start with:

```sh
garageai doctor
```

It prints the machine, the GarageAI tunnel, the heartbeat, every runtime it finds and its models, then the
problems with a fix for each. `garageai doctor --json` is the same as JSON (the profile that
connect also reports to the portal).

Severity: **error** means buyers cannot be served, **warning** means they are served worse or will
not be after a restart, **info** is worth knowing.

## The machine

### `mac_sleeps` (info)
The Mac sleeps some minutes after its display turns off. A sleeping Mac drops off the tunnel, and the
gateway sees the garage as down (on garage-m2 this was an 8-minute "tunnel down" alert).

- **MacBook (Air, Pro):** System Settings → Battery → **Options…** → turn on *Prevent automatic
  sleeping on power adapter when the display is off*. It only holds **on the power adapter**: on
  battery a MacBook sleeps anyway, so a MacBook garage is a garage while it is plugged in.
  *Wake for network access* can stay on *Only on Power Adapter* or *Always*.
- **Mac Studio, Mac mini, iMac (no battery):** System Settings → Energy → turn on *Prevent
  automatic sleeping when the display is off*. Also turn on *Start up automatically after a power
  failure*, so a power cut does not take the garage offline until someone presses the button.
- The display may still turn off: that does not matter, only sleep does.
- Check: `pmset -g` shows `sleep 0` (on a MacBook: while plugged in), and doctor no longer reports it.

### `low_disk` (warning)
Less than 5 GB free on the system disk. Door's self-update writes a second copy of itself before
it swaps, and a model is a few GB, so both can fail with "no space left on device" (garage-m1,
2026-11-11). Empty the trash and remove models the garage no longer serves.

### `no_gpu` (info)
No GPU found (nvidia-smi, rocm-smi, Apple silicon). Fine for a test; a CPU garage is too slow to sell.

## The GarageAI tunnel

Every garage carries its own tunnel in Door (docs/bridge-tunnel.md): no network interface, no
routes, no sudo for the network, and the runtime stays on `127.0.0.1`. Door dials out to the
gateway over UDP 51830 and forwards the tunnel to the runtime locally. It was opt-in in v0.4.0
(`--tunnel bridge`) and the default since v0.4.2; the NetBird mesh it replaced is gone from Door,
and the old options (`--setup-key`, `--management-url`, `--tunnel`, `--skip-install`) only print
that and stop: run `garageai connect` without them.

### `tunnel_missing` / `tunnel_stopped` (error)
The machine is linked, but the tunnel service is not installed or not running,
so the gateway cannot reach it. Restart it (`sudo systemctl restart garageai-tunnel` on Linux,
`sudo launchctl kickstart -k system/eu.garageai.tunnel` on macOS), or run
`garageai connect` again. The service log is `/var/log/garageai-tunnel.log` on
macOS and `journalctl -u garageai-tunnel` on Linux.

- **No handshake with the hub:** the network blocks UDP out (some offices and hotspots). Check that
  it allows outgoing UDP to the gateway's port (51830). There is no fallback for such networks yet
  (a TCP fallback is planned).
- **After sleep or a network change** the tunnel reconnects by itself within a few seconds.
- **A new tunnel garage's first handshakes can go unanswered for a few seconds:** the hub learns
  about it from the portal on its next round (every 10 s). Door waits up to a minute and says so.
  Before v0.4.1 it gave up after 20 s ("No answer from the gateway's tunnel hub"); running the
  command again worked, because the hub knew the garage by then.
- **"Could not install the tunnel service: launchctl bootstrap ... Bootstrap failed: 5: Input/output
  error"** (macOS, connect run again over a running tunnel): launchd was still tearing the old
  service down when Door registered the new one. Run
  `sudo launchctl bootstrap system /Library/LaunchDaemons/eu.garageai.tunnel.plist` once the
  tunnel is down for good, or run connect again. Since v0.5.1 Door waits for the teardown and
  retries. Learned: garage-m1 and garage-m4 both hit it on 2026-10-12 when updating to v0.5.0 by
  running the install command.
- **The runtime on localhost is correct**: the tunnel reaches it there, and listening on the
  network is not needed. Older Door versions reported `localhost_only` (and, on a Mac,
  `ollama_host_not_persistent`) on garages that were not on the tunnel; neither exists any more.

## The runtime

### `no_runtime` (error)
No OpenAI-compatible runtime answers on this machine. Start it (Ollama, LM Studio, vLLM,
llama.cpp, ...) and run doctor again.

Learned: macOS's AirPlay receiver answers on port 5000 with 403 and looks like a server; doctor
ignores it.

### `small_context` (warning, Ollama)
Ollama runs the model with a small context window (default 4096 tokens) and silently cuts longer
prompts. Coding agents send far longer ones. Set `OLLAMA_CONTEXT_LENGTH` (doctor says how much this
machine can take, e.g. 8192 on 8 GB; Ollama app: Settings → Context length) the way you always
start Ollama, and restart it. The heartbeat reports the new window within 5 minutes; no need to
connect again. Until then the gateway knows the real window and rejects longer prompts instead of
letting them be cut.

Learned: `launchctl setenv` does not reach Ollama run by `brew services`; set it in the service's
own environment, or use the app.

### `port_mismatch` (error)
The garage is registered with one port, but the runtime answers on another. Start the runtime on
the registered port, or run the connect command again with `--port`. Since v1.5.5
`garageai runtime install` does this itself when the runtime the garage was set up with no longer
answers (Ollama removed, then Runner installed): it moves the garage to Runner and keeps the link.

### `needs_api_key` (info)
The runtime wants an API key (vLLM and SGLang usually run with one, since they listen on the
network by default; Ollama and LM Studio usually have none). Since v0.4.4 connect finds the key
itself where the runtime was started (its command line `--api-key`, its environment, or the Docker
container's command and environment) and otherwise asks for it with hidden input. `garageai doctor`
run as a normal user cannot read the key (Door's configuration is root-only), so it reports
`needs_api_key` and 0 models: run `sudo garageai doctor` to probe with the key; the heartbeat, which
runs as root, uses it already. Never paste it in
a chat or a ticket. With the GarageAI tunnel the runtime does not need to listen on the network at
all: start vLLM with `--host 127.0.0.1` and the key becomes a second lock instead of the only one.

### `runtime_in_terminal` (warning)
The runtime runs in a terminal window (`ollama serve` typed into a shell, for example). It stops
when that window is closed or the machine restarts, and the garage goes offline until someone
starts it again. Run it as a service: the Ollama app keeps Ollama running (macOS), Linux has the
`ollama` systemd service, vLLM runs as a systemd unit or in Docker with `--restart unless-stopped`.
Learned: garage-m2 served buyers for two days from a terminal window nobody remembered.

### `runtime_user_session` (info, macOS)
The runtime runs as a LaunchAgent in your login session (Homebrew's `brew services`, or an agent you
made), on a Mac with several user accounts. It stops when you log out. Another user logging in with
fast user switching is fine, as long as your account stays logged in. For a shared Mac, run the
runtime as a system service (a LaunchDaemon). Learned: garage-m4 went offline when another family
member logged the operator out.

### Xyntetik Runner
Recognised since v0.6.2 (`runner` process, `runner_` counters on `/metrics`), default port 8080.
It serves localhost only by design and rejects requests whose `Host` is not loopback, so it works
with the GarageAI tunnel, which reaches it on `127.0.0.1`. Start it with
`runner -m <model.gguf> --serve --port 8080 --parallel 2`; it reports cached prompt tokens by
itself. Under evaluation as a recommended engine (docs/inference-engines.md §8).

Runner that `garageai runtime install` installed **follows Door**: when a Door update brings
a newer pinned Runner release, the heartbeat upgrades Runner too, only while it serves nothing
(no active request, none in the last minute), with the same model, port and context window. The
previous binary is kept and restored if the new one does not answer within 3 minutes. Turn it off
with `garageai connect --no-auto-update` (the same switch as Door's own updates).

### `runner_update_failed` (warning)
Door tried to move Runner to the release it pins, the new Runner did not answer within 3
minutes, and Door went back to the previous release, which serves as before (the message names
both and the reason). Nothing is lost; the garage keeps serving. Look at Runner's log
(`/var/log/garageai-runner.log` on Linux and macOS, `runner.log` next to Door on Windows) and
try by hand with `garageai runtime install --force`; tell us what the log says.

### `runner_runs_as_root` (info)
Runner should run as an account of its own without rights (docs/garage-security.md). Door tried to
move it there and went back, because Runner did not start or was clearly slower that way, which means
it did not reach the GPU (the message says which). The garage serves as before. Door tries again
with its next version. Tell us what the message and `/var/log/garageai-runner.log` say.

### `no_cached_token_report` (info, vLLM)
vLLM does not report cached prompt tokens, so buyers pay full price for prefix-cache hits. Add
`--enable-prompt-tokens-details` to the vLLM command.

## Models managed by GarageAI

Since v0.6.0 the portal can ask a garage to fetch or remove a model (My garages → Add, or
GarageAI Smart choosing in-demand models for the machine; docs/bridge.md). The heartbeat carries
the wish list, Door asks Ollama to pull (`/api/pull`), reports progress ("2.1 of 4.7 GB") and,
when it is there, the next heartbeat offers the model. `garageai models` shows the list and how
each went. Ollama only for now. A model the operator added themselves is never removed by Door
("refused" in the list); one Door fetched can be. Door keeps 10 GB free on the disk and
refuses a pull that would not.

### `model_pull_failed` (warning)
GarageAI asked this garage to fetch a model and Ollama could not (the reason is in the message:
no route to ollama.com, not enough disk, a model name that does not exist). Door tries again
after an hour, not every 5 minutes. Check the disk (`df -h`) and that `ollama pull <model>` works
by hand; if it does, the next retry will too. `garageai models` shows the state.

## Planned absences: pause, and a runtime manager's state

Since v0.6.5 a garage can say that it is away on purpose, and the portal then sends buyers
elsewhere, finishes requests in flight, and raises no alert:

- **`sudo garageai pause --reason "redeploy" --for 15m`** / **`sudo garageai resume`**: for a
  reboot, a model change, a GPU you need yourself for a while. Without `--for` it lasts until
  resume. The heartbeat goes out at once, so the portal reacts within seconds.
- **A runtime manager's state file** (vLLM Panel 1.28.0 and later writes
  `~/.local/state/vllm-panel/state.json`): Door reads it and treats `maintenance`,
  `starting` and `stopped` as planned absences, with the manager's reason and ETA. Doctor shows
  "State maintenance (redeploy) since 21:11, until ~21:26, by vLLM Panel". The tunnel service
  checks it every 10 seconds. A stale file (older than 3 minutes: the panel's agent is gone) is
  ignored and doctor says so.

- **On battery (since v1.7.0):** a machine that runs on battery reports itself *away*, and is on
  the market again when it is plugged in. An unplugged laptop sleeps or leaves the network, and
  buyers' requests then fail (garage-m1 failed 18 of 22 of the portal's tests in a day). Doctor
  says "on battery: away for buyers until plugged in". `sudo garageai battery serve` keeps the
  garage on the market on battery; `sudo garageai battery away` goes back. `garageai battery`
  shows which one is set.

### Paused by GarageAI
GarageAI's admin can pause a garage in the portal (a machine that fails tests for a long time, or
a request to stop). `garageai resume` and the portal's own Resume button do not lift that pause.
Since v1.7.0 doctor, `garageai resume` and the menu-bar icon say "paused by GarageAI" when the
portal reports it; before that nothing on the machine said so, and two of our own garages were
paused for weeks unnoticed. Write to support@garageai.eu to have it lifted.

### `runtime_manager_failed` (error)
The runtime manager (vLLM Panel) reports that the model failed to start or the container exited;
its reason is in the message. Open the panel for the log. Buyers are not routed here until the
model serves again.

## Taking a break, or leaving

Four steps, from lightest to final. Tried on a MacBook (garage-m5) on 2026-12-29.

| You want to | Do | Still running | Back again |
|---|---|---|---|
| Keep buyers away for a while | `garageai pause` | tunnel, runtime, heartbeat | `garageai resume`, on the market in under a minute |
| Close the way in, and keep everything installed | pause, then turn the services off (below) | nothing of GarageAI's but the menu-bar icon | turn them on, then `garageai resume` |
| Leave | `garageai uninstall` | your own runtime, if you had one | `garageai runtime install` if Door installed Runner, then `garageai connect` and choose the same garage |
| Leave no trace | `garageai uninstall --purge`, then remove the garage under My garages | your own runtime, if you had one | install and connect as a new garage |

On macOS and Windows the menu-bar icon has **Pause…**, **Resume…** and **Uninstall GarageAI Door…**
too (since v1.9.1). They open a terminal with the same commands, where you confirm.

**A pause stops buyers, not the tunnel.** Your own `mine/<garage>/...` address keeps working. To
have nothing reach the machine, turn the services off too. It lasts through a restart.

macOS, off and on:

```sh
for s in bridge tunnel runner; do sudo launchctl disable system/eu.garageai.$s; sudo launchctl bootout system/eu.garageai.$s; done
for s in runner tunnel bridge; do sudo launchctl enable system/eu.garageai.$s; sudo launchctl bootstrap system /Library/LaunchDaemons/eu.garageai.$s.plist; done
```

Linux, off and on:

```sh
sudo systemctl disable --now garageai-bridge.timer garageai-tunnel garageai-runner
sudo systemctl enable --now garageai-runner garageai-tunnel garageai-bridge.timer
```

`runner` is there only when Door installed Xyntetik Runner; an error about it is harmless
otherwise. Turn the services on before you install a new version of Door. The pause is still there
when they come back, so nothing is sold until `garageai resume`. If the first heartbeat goes out
before the model has loaded, the portal says `no_runtime` until the next one.

To check that nothing of GarageAI's runs (macOS and Linux), this prints nothing but perhaps the
menu-bar icon (`garageai tray`):

```sh
ps -axo user,command | grep -i '[g]arageai'
```

**Three times `garageai` in macOS's list?** System Settings → General → Login Items & Extensions
shows Door's background services by program name only: the tunnel (always running), the heartbeat
(runs for a moment every 5 minutes, so mostly "Not running") and the menu-bar icon. `runner` is
Xyntetik Runner. Leave the switches on; turning one off stops that service.

**What uninstall does (since v1.9.1):** takes the garage off the market first, then removes the
heartbeat, the tunnel, its key and account, Door's settings, the menu-bar icon, and Runner's
service when Door installed it (`--keep-runner` leaves Runner serving on localhost for yourself).
Ollama, vLLM and other runtimes of your own are not touched.

**What it leaves:** Runner's program and downloaded models (often tens of GB; uninstall says how
much and where), Runner's account, the logs in `/var/log/garageai-*.log`, and the `garageai`
command. `--purge` deletes all of it but the command, which you delete yourself. The garage stays
in the portal, as offline, until you remove it under My garages.

**Before v1.9.1** uninstall left Runner running, on localhost only: `garageai runtime remove` stops
it.

## No runtime yet: `garageai runtime`

`garageai runtime` says whether Xyntetik Runner, a one-file engine, fits this machine and which
model it would serve; `garageai runtime install` installs it as a service (it asks for sudo or
Administrator) and waits until the model is downloaded. Then `garageai connect`. It says "keep it"
when Ollama or another runtime already serves models (Door works with those), and "not yet" on
ARM Linux (DGX Spark), Intel Macs and Windows on ARM. AMD and Intel graphics run on the
processor. `garageai runtime remove` stops it; the model stays downloaded.

## Windows

Since Door v1.0.0 Windows is a first-class garage. Install with the line from the portal's
Windows tab, pasted into PowerShell:
`irm https://raw.githubusercontent.com/magnusfroste/garageai/main/cli/install.ps1 | iex; garageai connect`.
The heartbeat is a scheduled task ("GarageAI Bridge heartbeat": the task keeps the old name; every 5 minutes as SYSTEM), the
tunnel a Windows service ("GarageAIBridgeTunnel", starts with Windows, log in
`%ProgramData%\GarageAI\tunnel.log`). Configuration and keys live in `%ProgramData%\GarageAI`,
readable by Administrators and SYSTEM only. Self-update works (the old exe steps aside as
`.old`). Check with `sc query GarageAIBridgeTunnel` and `schtasks /Query /TN "GarageAI Bridge
heartbeat"`. The runtime (Ollama for Windows, LM Studio, llama.cpp) listens on localhost as on
a Mac; the tunnel reaches it there.

What the first Windows operators ran into, in the order they meet it:

- **Administrator, not Defender.** Door installs Windows services, which needs Administrator.
  Since v1.0.4 `garageai connect` in a normal PowerShell asks for it itself: Windows shows its
  Yes/No dialog, answer Yes, and Door continues in a new window that stays open at the end.
  Before v1.0.4 it stopped with "Open PowerShell as Administrator", which reads like a block but
  is not one. Open an elevated PowerShell yourself: right-click **Start** → **Terminal (Admin)**
  or **Windows PowerShell (Admin)** → Yes. The title bar then starts with "Administrator:".
  Then `garageai connect` (the program is installed already). **Do not add Defender exclusions
  for this**: Defender is only involved when Windows Security says it removed garageai.exe (see
  below), and the exclusion settings are a dead end otherwise (Torbjörn, 2026-10-17).
- **"garageai is not recognized"** right after installing: a PowerShell window opened before the
  installation does not see the new PATH. Open a new one. (If a new window does not know it
  either, see the Defender section.)
- **The garage name** is asked in the browser when you approve the computer.
- **Ollama's window.** Ollama for Windows runs models with a 4096-token window; buyers' tools
  send longer prompts (`small_context`). Ollama app → Settings → Context length, or in PowerShell
  `setx OLLAMA_CONTEXT_LENGTH 8192`, then quit Ollama in the system tray and start it again.
- **A second "llamacpp" runtime on a random port** with a sha256 name in doctor is Ollama's own
  model process, not something you started. Door v1.0.4 no longer lists it.
- **Ryzen or Intel laptops** (Radeon or Intel graphics built into the processor): Ollama on
  Windows runs on the processor, and doctor says `no_gpu`. That is correct, and fine for a
  small model (qwen3:0.6b, qwen3:4b); larger models get too slow for buyers.
- **Ollama for Windows** runs in the user's session (tray app): when nobody is logged in, the
  garage has no runtime. Keep the user logged in (locking the screen is fine); Door reports
  `runtime_user_session` as on a Mac.
- **The tunnel service stood still** (`tunnel_stopped`): since v1.0.4 the heartbeat starts it
  again within 5 minutes, and Windows restarts it after an error exit. By hand:
  `sc.exe start GarageAIBridgeTunnel`; the reason is at the end of `tunnel.log`.
- **Installing Ollama takes 10–15 minutes** on a small or cloud machine: the installer unpacks
  about 2 GB of GPU libraries and Defender scans each file. It has not hung.

### `windows_sleeps` (info)
The PC sleeps on the power adapter after some minutes, or when the lid is closed. A sleeping PC
is offline for buyers, as a sleeping Mac is (`mac_sleeps`). In PowerShell as Administrator:

```powershell
powercfg /change standby-timeout-ac 0; powercfg /setacvalueindex SCHEME_CURRENT SUB_BUTTONS LIDACTION 0; powercfg /setactive SCHEME_CURRENT
```

That keeps it awake on the power adapter, also with the lid closed; on battery your own settings
still apply, and Door reports a laptop on battery as away rather than down. Settings → System →
Power has the same switches.

### Windows Defender removed garageai.exe (false positive)
Only when Windows Security actually says so. Unsigned Go programs are sometimes quarantined by
Windows Defender right after download (it did not happen on the first Windows garages). The
symptom is "garageai is not recognized" in a new PowerShell window after an installation that
looked fine, or a garage that goes silent after a Defender signature update (Ops sees it as
"tunnel down", same as a PC that is off). Windows Security → Virus & threat protection →
Protection history shows the removal.

- **Fix:** in PowerShell as Administrator:
  `Add-MpPreference -ExclusionPath "$env:LOCALAPPDATA\Programs\GarageAI","$env:ProgramData\GarageAI"`,
  then run the install line again. install.ps1 detects the removal and prints these steps.
- **Make it stop:** submit the exe at https://www.microsoft.com/wdsi/filesubmission as a false
  positive; Microsoft usually clears it within a day. Code signing (planned) removes the problem.

## The heartbeat

### `heartbeat_missing` / `heartbeat_stopped` (warning)
The heartbeat reports the garage's models every 5 minutes; without it, a model you load or remove
is not picked up. Run `garageai connect` again. The Operations Center also warns when a garage
answers but has sent no heartbeat for 20 minutes.

### `heartbeat_rejected` (error)
The portal rejects the heartbeat's token: it was replaced (a new command was made for this garage)
or the garage was deleted. My garages → New command, run it here.

Learned: do not paste the connect command (it contains the garage's token) into chats or tickets.
If you did, make a new command: the old token stops working.

### `service_binary_unsafe` (error)
The heartbeat runs as root, from a file a normal user account can change: anything running as that
user could get root. Run the install command again, which updates the service:

```sh
curl -fsSL https://raw.githubusercontent.com/magnusfroste/garageai/main/cli/install.sh | sh
```

or `sudo garageai install-service`. The service then runs its own root-only copy
(`/Library/Application Support/GarageAI/garageai` on macOS, `/usr/local/lib/garageai/garageai` on
Linux). Learned: Door rc1 set up services that ran the copy in the operator's home.

## Updating Door

Since v0.5.0 Door updates itself: the portal tells the heartbeat which version garages should run
(the "stable" version, promoted by GarageAI after it has run on our own garages), and Door
fetches that release, checks it against SHA256SUMS, runs the new binary once, and only then swaps
the service's copy and restarts the tunnel. The heartbeat runs the new version from its next run.
Your own `garageai` command is refreshed too when it is in `/usr/local/bin` or `~/.local/bin`.
The menu-bar or notification-area icon restarts itself within a minute or two of an update
(since v1.5.6); before that it showed the old icon until it was started again.
`garageai connect --no-auto-update` keeps a version until you run `garageai update` yourself.

### `update_failed` (warning)
The last self-update did not go through (the reason is in the message: no route to github.com, a
checksum mismatch, or a binary that did not run). Run `garageai update`; if it fails the same way,
check the machine's internet access to github.com. Nothing was replaced: Door keeps running the
version it had.

## Mix-ups we have seen

- **`garageai: command not found` right after installing.** Before 2026-10-13 the installer put
  Door in `~/.local/bin` whenever `/usr/local/bin` was not writable (always, on a Mac), and that
  directory is not on a Mac's PATH. Either add it
  (`echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc && source ~/.zshrc`) or run the install
  command again: it now installs to `/usr/local/bin` with sudo. The heartbeat and the tunnel were
  never affected; they run the root-only copy.
- **`garageai connect` wants the browser although the garage is linked.** Before v0.6.7 every
  connect without a token started the link flow, even to change the runtime or the port. Since
  v0.6.7 a linked machine keeps its link ("Already linked as garage-m1"); `--relink` links again
  on purpose (a new account, a renamed garage).
- **A register token left in the shell.** `export GARAGEAI_REGISTER_TOKEN=…` from an old connect
  command stays in that terminal. Door then skips the browser link and uses the old token. Since
  v0.4.1 it at least uses GarageAI's own portal address with it; to link afresh, open a new
  terminal or `unset GARAGEAI_REGISTER_TOKEN GARAGEAI_REGISTER_URL`.
- **The terminal waits for a password behind the browser.** After approving in the browser, the
  terminal asked for the sudo password, out of sight. Since v0.4.1 Door asks for it first, before
  the browser opens.

- **One garage name, two machines.** A garage was first set up on one laptop, whose settings were
  then deleted, and later connected from another laptop under the same name. The token belonged to
  the first machine, so the second had to be paired again. Give every
  machine its own garage (`garage-m2`, `garage-m3`, ...). Planned: Door sends a machine id, and
  the portal warns when a garage suddenly comes from another machine.
- **A garage that is "offline" though everything runs:** check that its models are not disabled
  by an admin (Admin → Models); routing needs both.
