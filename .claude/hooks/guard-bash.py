#!/usr/bin/env python3
"""Claude Code PreToolUse hook for Bash.

Blocks commands that would leak the GitLab token or break the branch rules
in .claude/skills/branch-workflow, and commands that
break the CLAUDE.md hard rules: changing the cluster outside the dev
namespace, reading Secrets or the age key, touching MGMT or the router,
sudo on a node beyond read-only diagnostics, terraform apply and
ansible-playbook without --check. Exit 2 blocks the call and hands
stderr back to Claude. The patterns are deliberately broad: a false positive
costs a rephrase (for a commit message, use `git commit -F <file>`), a miss
costs a token rotation.
"""
import json
import re
import subprocess
import sys

TOKEN = r"\$\{?(?:GITLAB_)?TOKEN(?:_\w+)?\b"  # $TOKEN, $GITLAB_TOKEN, $TOKEN_PUBLIC, ...
GIT = r"\b(?:git|gl_git)\b"
SEG = r"[^|;&\n]*"  # the rest of one simple command

RULES = [
    (r"https?://[^\s/@'\"]+:[^\s/@'\"]+@",
     "credentials in a URL. Use gl_git, which sends the token as an HTTP header through GIT_CONFIG_* env"),
    (r"\b(?:curl|wget)\b" + SEG + TOKEN,
     "the token in a curl/wget argument. Use `glab api` (it reads GITLAB_TOKEN from the environment)"),
    (r"\becho\b" + SEG + TOKEN + r"|\bprintenv\b|(?:^|[;&|(]\s*)env\s*(?:$|[|;&>)])|\bcat\b" + SEG + r"token\.sh",
     "printing the token or the environment"),
    (r"(?:^|[\s;&|(])ps\s+(?:\S*\s+)*(?:-\w*[efAF]\w*|a\w*x\w*|x\w*a\w*)\b",
     "a process listing with arguments, which shows any token on a command line. Use `pgrep -f <name>` (PIDs only)"),
    (r"\bpgrep\b" + SEG + r"\s-\w*[al]\w*\b|/proc/\S*/cmdline",
     "a process listing with arguments. Use `pgrep -f <name>` without -a/-l"),
    (r"\bpkill\b" + SEG + r"\s-\w*f\w*\b",
     "pkill -f, which also matches (and kills) the calling shell. Use `pgrep -f`, then `kill <pid>`"),
    (GIT + SEG + r"\bpush\b" + SEG + r"--(?:all|mirror)\b",
     "git push --all/--mirror"),
    (GIT + SEG + r"\bpush\b" + SEG + r"(?:\s|:|=)(?:refs/heads/)?(?:main|master)(?=$|[\s'\"])",
     "a push to main or master. Push the topic branch and let the user merge the MR"),
    (GIT + SEG + r"\b(?:commit|push)\b" + SEG + r"--no-verify\b|" + GIT + SEG + r"\bcommit\b" + SEG + r"\s-[a-zA-Z]*n[a-zA-Z]*\b",
     "skipping the git hooks (--no-verify / -n)"),
    (r"-c\s+core\.hooksPath|\bconfig\b" + SEG + r"core\.hooksPath\s+(?!\.githooks\b)\S|--unset" + SEG + r"core\.hooksPath",
     "changing core.hooksPath away from .githooks"),
]


# ---: the CLAUDE.md hard rules, made mechanical ---------------------
#
# These look at each simple command's first word, so text that merely
# mentions kubectl (a commit message, a heredoc writing a runbook) passes.
# What they can't see: a mutating command hidden in a script file, or a
# manifest applied to `-n dev` that is really cluster-scoped. RBAC (the
# dev-agent kubeconfig) is the backstop for those; this hook is the
# first line, with messages that say what to do instead.

HANDOFF = "write it into the runbook as a step for the user"

KUBE_MUTATING = {
    "kubectl": {"apply", "create", "delete", "patch", "edit", "replace", "scale", "rollout",
                "annotate", "label", "drain", "cordon", "uncordon", "taint", "exec", "cp",
                "set", "autoscale", "expose", "run", "debug"},
    "helm": {"install", "upgrade", "uninstall", "delete", "rollback"},
    "flux": {"create", "delete", "suspend", "resume", "reconcile", "bootstrap", "install",
             "uninstall"},
}
READONLY_SUBVERB = {("kubectl", "rollout"): {"status", "history"}}
DEV_NS = re.compile(r"(?:^|\s)(?:-n\s*|--namespace[=\s])['\"]?dev['\"]?(?=\s|$)")
ALL_NS = re.compile(r"(?:^|\s)(?:-A|--all-namespaces)(?=\s|$|=)")
# Flags of kubectl/helm/flux that take a value, so the verb is found after them.
VALUE_FLAGS = re.compile(r"^-(?:n|l|f|o|c)$|^--(?:namespace|context|cluster|user|selector|"
                         r"filename|output|kube-context|kubeconfig|server|token|as|as-group)$")

# MGMT, and the router's address in each zone.
MGMT_HOSTS = re.compile(r"\b10\.20\.30\.\d{1,3}\b|\b10\.20\.(?:88|10|20)\.1\b(?!\d|\.)"
                        r"|(?:@|\s)(?:hypervisor|core-switch|home-router)\b")
NET_TOOLS = {"ssh", "scp", "sftp", "rsync", "curl", "wget", "nc", "ncat", "telnet", "ssh-copy-id"}

# `sudo <cmd>` shapes allowed in a remote ssh command: read-only node
# diagnostics. Anything else under sudo on a node is the user's.
SUDO_READONLY = re.compile(
    r"^(?:journalctl\b"
    r"|systemctl\s+(?:status|show|is-active|is-enabled|is-failed|list-units|list-timers|cat)\b"
    r"|crictl\s+(?:ps|pods|images|img|logs|inspect|inspectp|inspecti|stats|statsp|info|version)\b"
    r"|k3s\s+(?:check-config|--version)\b"
    r"|(?:cat|head|tail|ls|stat|du|df|dmesg|ss|lsblk|blkid|findmnt|free|uptime|top\s+-b)\b"
    r"|ip\s+(?:-\w+\s+)*(?:a|addr|r|route|link|neigh)\b"
    r"|iptables(?:-save|\s+-\w*[LS])|nft\s+list\b)")
# ...but not ones that read credentials.
SUDO_SECRET_PATHS = re.compile(r"/var/lib/rancher/k3s/server/(?:token|node-token|tls|cred|db)"
                               r"|/etc/rancher/k3s/k3s\.yaml|/etc/shadow|\.ssh/|/etc/rancher/k3s/registries")


def strip_heredocs(cmd):
    """Drops heredoc bodies: they're file contents, not commands."""
    return re.sub(r"<<-?\s*(['\"]?)(\w+)\1([^\n]*)\n.*?\n\s*\2(?=\s|$)", r"\3",
                  cmd, flags=re.S)


MESSAGE_FLAG = re.compile(r"(?:^|(?<=\s))(?:-m|--message|--description|--title)(?:=|\s+)(?=['\"])")


def strip_messages(cmd):
    """Blanks the message arguments of glab and git commit when they can't run
    anything: single-quoted, or double-quoted with no ` or $( left after the
    escapes. A note or MR text that mentions `kubectl run` is prose, not a
    command; a message with a live substitution keeps being checked."""
    if not re.search(r"\bglab\b|\bgit\b[^\n]*\bcommit\b", cmd):
        return cmd
    out, i = [], 0
    while (m := MESSAGE_FLAG.search(cmd, i)):
        start = m.end()
        if cmd[start] == "'":
            end, literal = cmd.find("'", start + 1), True
        else:
            end, literal, k = -1, True, start + 1
            while k < len(cmd):
                if cmd[k] == "\\":
                    k += 2
                    continue
                if cmd[k] == '"':
                    end = k
                    break
                if cmd[k] == "`" or cmd.startswith("$(", k):
                    literal = False
                k += 1
        if end < 0:  # unterminated: leave the rest as it is
            break
        out.append(cmd[i:start] + ("''" if literal else cmd[start:end + 1]))
        i = end + 1
    return "".join(out) + cmd[i:]


def segments(cmd):
    """Yields (command word, argument string) for each simple command."""
    for seg in re.split(r"\|\||&&|[;|&\n(){}`]|\$\(", cmd):
        words = seg.split()
        # Skip prefixes that don't change which program runs.
        while words and (re.match(r"^\w+=", words[0]) or words[0] in
                         ("sudo", "command", "exec", "time", "nohup", "env", "then", "do", "else", "!")):
            words = words[1:]
        if words and words[0] == "timeout" and len(words) > 1:
            words = words[2:]
        if words:
            yield words[0].rsplit("/", 1)[-1], " ".join(words[1:])


def verb_of(args):
    """The first positional argument and the one after it."""
    words, pos, skip = args.split(), [], False
    for w in words:
        if skip:
            skip = False
        elif w.startswith("-"):
            skip = bool(VALUE_FLAGS.match(w))
        else:
            pos.append(w.strip("'\""))
    return (pos + ["", ""])[:2]


def check_kube(prog, args):
    if prog not in KUBE_MUTATING:
        return None
    if re.search(r"--kubeconfig\b|(?:^|\s)--(?:context|as|as-group|token|server)\b", args):
        return (f"{prog} with a kubeconfig, context or identity override. Agent sessions use the "
                "kubeconfig in KUBECONFIG (dev-agent) and nothing else")
    verb, sub = verb_of(args)
    if prog == "kubectl" and verb in ("get", "describe", "edit") and \
            re.search(r"(?:^|\s)(?:secrets?|secret/\S+)(?=\s|$|,)", args) and \
            re.search(r"(?:^|\s)(?:-o|--output)[=\s]*(?:yaml|json|jsonpath|go-template|template)", args):
        return ("reading Secret values. Check that a Secret exists with `kubectl get secret <name>` "
                "(no -o); the values live sops-encrypted in git")
    if verb in KUBE_MUTATING[prog] and sub not in READONLY_SUBVERB.get((prog, verb), ()):
        # A dry run only reads; `--dry-run=server` asks the API to validate.
        if prog in ("kubectl", "helm") and re.search(r"(?:^|\s)--dry-run(?:=(?:client|server))?(?=\s|$)", args):
            return None
        if DEV_NS.search(args) and not ALL_NS.search(args) and prog != "flux":
            return None
        return (f"`{prog} {verb}` outside the dev namespace. Production changes go through git: "
                f"commit the manifest and let Flux apply it, or {HANDOFF} "
                "(the runbook for anything Flux itself needs)")
    return None


def check_hosts(prog, args, rest):
    if prog in NET_TOOLS and MGMT_HOSTS.search(" " + args):
        return (f"{prog} to MGMT or the router. The user applies router, switch and Proxmox "
                f"changes: {HANDOFF} (Safe Mode, apply order and rollback for RouterOS)")
    if prog == "ssh":
        for m in re.finditer(r"\bsudo\s+(?:-\S+\s+)*([^;&|'\"\n]+)", rest):
            remote = m.group(1).strip()
            if not SUDO_READONLY.match(remote) or SUDO_SECRET_PATHS.search(remote):
                return (f"`sudo {remote.split()[0] if remote else ''}` on a node. Only read-only "
                        "diagnostics run from here (journalctl, systemctl status, crictl ps/logs, "
                        f"cat/ls/df, ip, iptables -L); for anything else {HANDOFF}")
    return None


def check_tools(prog, args):
    verb = verb_of(args)[0]
    if prog in ("terraform", "tofu") and verb in ("apply", "destroy", "import") or \
            prog in ("terraform", "tofu") and verb == "state" and \
            re.search(r"\b(?:rm|mv|push|replace-provider)\b", args):
        return (f"`{prog} {verb}` changes the cloud provider. Run `{prog} plan` and "
                f"{HANDOFF}")
    if prog == "ansible-playbook" and not re.search(r"(?:^|\s)(?:--check|-C)(?=\s|$)", args):
        return f"ansible-playbook without --check. Run it with --check --diff and {HANDOFF}"
    encrypting = re.search(r"(?:^|\s)(?:-e|--encrypt)(?=\s|$)", args)
    if prog == "sops" and (re.search(r"(?:^|\s)(?:-d|--decrypt)(?=\s|$)", args) or
                           not encrypting and re.search(r"(?:^|\s)(?:-i|--in-place)(?=\s|$)", args) or
                           verb in ("decrypt", "edit", "exec-env", "exec-file", "set", "unset",
                                    "rotate", "updatekeys")):
        return ("sops that decrypts or rewrites a secret. The agent holds no age key by design "
                "; write the plaintext shape in the runbook and the user encrypts it with "
                "`sops -e -i`")
    if prog == "age" and re.search(r"(?:^|\s)(?:-d|--decrypt)(?=\s|$)", args):
        return "age --decrypt. The agent holds no age key by design"
    return None


AGE_KEY = re.compile(r"sops/age/keys\.txt|\.agekey\b|\bSOPS_AGE_KEY(?:_FILE|_CMD)?\b")


def check_platform(cmd):
    body = strip_messages(strip_heredocs(cmd))
    if AGE_KEY.search(body):
        return "touching the age private key. The agent never reads or uses it"
    if re.search(r"(?:^|[\s;&|(])(?:export\s+)?KUBECONFIG=", body):
        return ("a KUBECONFIG override. Agent sessions use the kubeconfig their settings give "
                "them (dev-agent) and nothing else")
    for prog, args in segments(body):
        m = re.search(r"(?<![\w./-])ssh\s", body) if prog == "ssh" else None
        rest = body[m.start():] if m else ""
        why = check_kube(prog, args) or check_hosts(prog, args, rest) or check_tools(prog, args)
        if why:
            return why
    return None


def git(cwd, *args):
    try:
        return subprocess.run(["git", "-C", cwd, *args], capture_output=True,
                              text=True, timeout=5).stdout.strip()
    except (OSError, subprocess.SubprocessError):
        return ""


def check(cmd, cwd):
    for pattern, why in RULES:
        if re.search(pattern, cmd):
            return why
    why = check_platform(cmd)
    if why:
        return why
    # A push that only deletes remote branches (`push --delete x`, `push -d x`)
    # sends nothing from the checkout, so the branch checked out doesn't matter.
    # Deleting main itself is still caught by the push-to-main rule, and GitLab
    # protects it anyway.
    pushes = [s for s in re.split(r"[|;&\n]", cmd) if re.search(GIT + r"[^|;&\n]*\spush(?=\s|$)", s)]
    if any(not re.search(r"\s(?:--delete|-d)(?=\s|$)", s) for s in pushes) \
            and git(cwd, "symbolic-ref", "--short", "-q", "HEAD") in ("main", "master"):
        return "a push while main/master is checked out. Check out the topic branch first"
    if re.search(GIT + SEG + r"\bcommit\b", cmd) and git(cwd, "rev-parse", "--is-inside-work-tree") == "true" \
            and git(cwd, "config", "core.hooksPath") != ".githooks":
        return "a commit without the pre-commit hook. Run `git config core.hooksPath .githooks` first"
    return None


def main():
    try:
        event = json.load(sys.stdin)
    except ValueError:
        return 0
    cmd = (event.get("tool_input") or {}).get("command") or ""
    why = check(cmd, event.get("cwd") or ".")
    if why:
        print(f"Blocked by .claude/hooks/guard-bash.py: {why}.", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
