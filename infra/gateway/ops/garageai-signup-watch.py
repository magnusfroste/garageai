#!/usr/bin/env python3
"""GarageAI signup watch: four times a day, a short Telegram note on new accounts and on what new
keys did, so a bot wave (2026-11-28, 12-01, 12-02: accounts farmed for starter credit) is seen
within hours instead of days.

Sources, no personal data in the message:
  - portal ops-summary (buyers.total, buyers.new_24h, starter_credit claimed/refused in 24 h): counts only;
  - gateway Postgres: LiteLLM users created in the window, requests and spend by users created
    within 48 h, refused (402) requests;
  - Traefik access log: the programs (User-Agent) that called /v1 from new users' time window.

  garageai-signup-watch            check the last 6 h and send the note
  garageai-signup-watch --dry-run  print the note instead of sending it

Config: /etc/garageai/gateway-health.env (GARAGEAI_PORTAL_URL, GARAGEAI_GATEWAY_KEY) and
/etc/garageai/telegram.env, both read as root.
"""
import json
import subprocess
import sys
import urllib.error
import urllib.request

WINDOW_H = 6
NEW_ACCOUNTS_ALERT = 5      # new portal accounts in 24 h that make the note a warning
NEW_GATEWAY_USERS_ALERT = 3  # new gateway users (accounts that got a key with credit) in the window
NEW_SPEND_ALERT = 0.10       # USD spent by users created within 48 h, in the window
PG = ["docker", "exec", "garageai-litellm-postgres-1", "psql", "-U", "litellm", "-d", "litellm", "-At", "-F", "|", "-c"]
UA = "garageai-signup-watch"


def load_env(path):
    env = {}
    try:
        with open(path) as f:
            for line in f:
                line = line.strip()
                if line and not line.startswith("#") and "=" in line:
                    k, v = line.split("=", 1)
                    env[k.strip()] = v.strip().strip('"').strip("'")
    except OSError:
        pass
    return env


def sql(query):
    out = subprocess.run(PG + [query], capture_output=True, text=True, timeout=60)
    return [row.split("|") for row in out.stdout.strip().splitlines() if row]


def portal_counts(env):
    url = env.get("GARAGEAI_PORTAL_URL", "").rstrip("/")
    req = urllib.request.Request(f"{url}/functions/v1/ops-summary",
                                 headers={"x-gateway-key": env.get("GARAGEAI_GATEWAY_KEY", ""), "User-Agent": UA})
    try:
        with urllib.request.urlopen(req, timeout=15) as r:
            data = json.load(r)
            b = data.get("buyers") or {}
            return b.get("total"), b.get("new_24h"), data.get("starter_credit")
    except Exception:  # noqa: BLE001 - the note says the portal did not answer
        return None, None, None


def gateway_facts():
    w = f"interval '{WINDOW_H} hours'"
    new_users = int(sql(f'select count(*) from "LiteLLM_UserTable" where created_at > now() - {w}')[0][0])
    rows = sql(
        'with fresh as (select user_id from "LiteLLM_UserTable" where created_at > now() - interval \'48 hours\') '
        'select count(*), count(distinct "user"), coalesce(round(sum(spend)::numeric, 4), 0), '
        "count(*) filter (where status = 'failure'), coalesce(sum(total_tokens), 0) "
        f'from "LiteLLM_SpendLogs" where "startTime" > now() - {w} and "user" in (select user_id from fresh)')
    reqs, users, spend, failed, tokens = rows[0]
    models = sql(
        'with fresh as (select user_id from "LiteLLM_UserTable" where created_at > now() - interval \'48 hours\') '
        'select model_group, count(*) from "LiteLLM_SpendLogs" '
        f'where "startTime" > now() - {w} and "user" in (select user_id from fresh) group by 1 order by 2 desc limit 4')
    return {"new_users": new_users, "reqs": int(reqs), "users": int(users), "spend": float(spend),
            "failed": int(failed), "tokens": int(tokens), "models": [(m, int(n)) for m, n in models]}


def refused_402():
    """Requests the gateway refused for budget (HTTP 402) in the window, from Traefik's log, with
    the programs that sent them. Counts and program names only."""
    out = subprocess.run(["docker", "logs", "--since", f"{WINDOW_H}h", "garageai-traefik"],
                         capture_output=True, text=True, timeout=120)
    n, agents = 0, {}
    for line in (out.stdout + out.stderr).splitlines():
        if '"POST /v1/' not in line or '" 402 ' not in line:
            continue
        n += 1
        parts = line.split('"')
        agent = parts[5] if len(parts) > 5 and parts[5] not in ("", "-") else "unknown"
        agents[agent[:40]] = agents.get(agent[:40], 0) + 1
    return n, sorted(agents.items(), key=lambda kv: -kv[1])[:3]


def telegram(cfg, text):
    body = json.dumps({"chat_id": cfg.get("TELEGRAM_CHAT_ID"), "text": text, "parse_mode": "HTML",
                       "disable_web_page_preview": True}).encode()
    req = urllib.request.Request(f"https://api.telegram.org/bot{cfg.get('TELEGRAM_BOT_TOKEN')}/sendMessage",
                                 data=body, headers={"Content-Type": "application/json", "User-Agent": UA})
    try:
        with urllib.request.urlopen(req, timeout=10) as r:
            return None if r.status == 200 else f"HTTP {r.status}"
    except urllib.error.HTTPError as e:
        return f"HTTP {e.code}"
    except Exception as e:  # noqa: BLE001
        return type(e).__name__


def html(s):
    return str(s).replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")


def main():
    env = load_env("/etc/garageai/gateway-health.env")
    total, new_24h, credit = portal_counts(env)
    g = gateway_facts()
    n402, agents = refused_402()
    warn = []
    if new_24h is not None and new_24h >= NEW_ACCOUNTS_ALERT:
        warn.append(f"{new_24h} new portal accounts in 24 h")
    if g["new_users"] >= NEW_GATEWAY_USERS_ALERT:
        warn.append(f"{g['new_users']} new gateway users in {WINDOW_H} h")
    if g["spend"] >= NEW_SPEND_ALERT:
        warn.append(f"new accounts spent {g['spend']:.2f} USD in {WINDOW_H} h")
    head = "⚠️ <b>Signup watch: look now</b>" if warn else "✅ Signup watch: quiet"
    lines = [head]
    lines += [f"• {html(w)}" for w in warn]
    portal = f"{new_24h} new in 24 h, {total} total" if total is not None else "portal did not answer"
    lines.append(f"Accounts: {portal}")
    if isinstance(credit, dict):
        # A new account gets nothing until it presses "Claim credit"; refusals say why it did not get it.
        reasons = ", ".join(f"{k} {v}" for k, v in sorted((credit.get("refused_by_reason_24h") or {}).items(), key=lambda kv: -kv[1]) if v)
        lines.append(f"Starter credit, 24 h: {credit.get('claimed_24h', 0)} claimed, {credit.get('refused_24h', 0)} refused"
                     + (f" ({html(reasons)})" if reasons else ""))
    lines.append(f"Gateway, last {WINDOW_H} h: {g['new_users']} new users; accounts &lt;48 h old made "
                 f"{g['reqs']} requests ({g['failed']} failed), {g['tokens']} tokens, {g['spend']:.4f} USD")
    if g["models"]:
        lines.append("Models: " + html(", ".join(f"{m} {n}" for m, n in g["models"])))
    if n402:
        lines.append(f"Refused for budget (402): {n402}, from " + html(", ".join(f"{a} {n}" for a, n in agents)))
    text = "\n".join(lines)
    if "--dry-run" in sys.argv:
        print(text)
        return 0
    err = telegram(load_env("/etc/garageai/telegram.env"), text)
    if err:
        print(f"garageai-signup-watch: Telegram failed: {err}", file=sys.stderr)
        return 1
    print("garageai-signup-watch: sent" + (" (warning)" if warn else ""))
    return 0


if __name__ == "__main__":
    sys.exit(main())
