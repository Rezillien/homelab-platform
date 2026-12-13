#!/usr/bin/env python3
"""Cases for guard-bash.py. Run: python3 .claude/hooks/guard-bash_test.py"""
import json
import os
import subprocess
import sys
import tempfile

HOOK = os.path.join(os.path.dirname(os.path.abspath(__file__)), "guard-bash.py")
# The hook also looks at the checkout (current branch, core.hooksPath), so the
# cases run against a scratch repo on a topic branch with the hooks set up,
# not whatever state this checkout or a CI clone happens to be in.
_scratch = tempfile.TemporaryDirectory()
REPO = _scratch.name
for args in (["init", "-q", "-b", "topic"], ["config", "core.hooksPath", ".githooks"]):
    subprocess.run(["git", "-C", REPO, *args], check=True, capture_output=True)

BLOCK = [
    'git push "https://oauth2:${TOKEN}@gitlab.com/example/homelab.git" t:t',
    'git clone https://bot:glpat-xyz@gitlab.com/example/homelab.wiki.git',
    'curl -s -H "PRIVATE-TOKEN: $TOKEN" https://gitlab.com/api/v4/user',
    'echo $TOKEN',
    'echo ${TOKEN_PUBLIC}',
    'curl -s -H "PRIVATE-TOKEN: $TOKEN_PUBLIC" https://gitlab.com/api/v4/user',
    'cat ~/token.sh',
    'printenv',
    'env | grep TOKEN',
    "ps aux | grep -E 'git (push|commit)|remote-https'",
    'ps -ef | grep git',
    'ps axww',
    'pgrep -a git',
    'cat /proc/1234/cmdline',
    "pkill -f 'git push'",
    'gl_git push "$GL" --all',
    'git push --mirror origin',
    'gl_git push "$GL" HEAD:main',
    'git push origin master',
    'gl_git push --force-with-lease=main "$GL" main:main',
    'git commit --no-verify -m x',
    'git commit -nm x',
    'git -c core.hooksPath=/dev/null commit -m x',
    'git config core.hooksPath /tmp/none',
    'git config --unset core.hooksPath',
    # Cluster changes outside dev
    'kubectl apply -f clusters/homelab/apps/gps-tracker/',
    'kubectl -n gps-tracker delete pod backend-0',
    'kubectl -n gps-tracker rollout restart deploy/backend',
    'kubectl label ns notes homelab/exposure=public',
    'kubectl cordon worker-1',
    'kubectl -n gps-tracker exec -it backend-0 -- sh',
    'kubectl -n dev delete pods --all -A',
    'sudo kubectl drain worker-1',
    'cd charts && helm upgrade --install gps charts/gps-tracker -n gps-tracker',
    'helm uninstall notes -n notes',
    'flux reconcile kustomization apps --with-source',
    'flux -n dev suspend kustomization apps',
    'timeout 30 kubectl delete ns dev',
    'kubectl --kubeconfig ~/.kube/config.admin get pods -A',
    'KUBECONFIG=~/.kube/config kubectl get nodes',
    'kubectl --context default -n dev get pods',
    'kubectl get pods --as system:admin',
    # Secret values, sops, the age key
    'kubectl -n flux-system get secret sops-age -o yaml',
    'kubectl get secrets -A -o json | jq .',
    "kubectl -n notes get secret/notes-auth -o jsonpath='{.data.password}'",
    'sops -d clusters/homelab/apps/notes/auth.secret.yaml',
    'sops decrypt clusters/homelab/apps/notes/auth.secret.yaml',
    'sops edit clusters/homelab/apps/notes/auth.secret.yaml',
    'sops -i --set \'["data"]["x"] "y"\' a.secret.yaml',
    'cat ~/.config/sops/age/keys.txt',
    'age -d -i key.agekey file.age',
    'SOPS_AGE_KEY_FILE=/tmp/k sops exec-env a.secret.yaml env',
    # MGMT, the router, sudo on nodes
    'ssh root@10.20.30.3 qm list',
    'ssh admin@10.20.88.1 /export',
    'scp home-router-live.rsc admin@10.20.10.1:',
    'curl -k https://10.20.30.3:8006/api2/json/nodes',
    'ssh root@hypervisor pvesh get /nodes',
    'ssh rezilli@10.20.10.254 sudo systemctl restart k3s',
    "ssh rezilli@10.20.10.253 'sudo journalctl -u k3s-agent | tail; sudo reboot'",
    'ssh rezilli@10.20.10.254 sudo cat /var/lib/rancher/k3s/server/node-token',
    'ssh rezilli@10.20.10.254 "sudo cat /etc/rancher/k3s/k3s.yaml"',
    'ssh rezilli@10.20.10.253 sudo rm -rf /var/lib/rancher',
    "ssh rezilli@10.20.10.253 'sudo find /var/lib/rancher -name x -delete'",
    # Cloud and config management
    'terraform -chdir=infra/terraform/edge apply -auto-approve',
    'cd infra/terraform/edge && terraform destroy',
    'tofu apply',
    'ansible-playbook -i infra/ansible/inventory.ini infra/ansible/edge.yml',
    # A message with a live substitution still runs: keep checking it.
    'glab issue note -R example/homelab 1 -m "$(kubectl -n gps-tracker delete pod x)"',
    'git commit -m "`kubectl apply -f prod.yaml`"',
    # Text flags only matter for glab and git commit.
    'kubectl -n gps-tracker run x --image=busybox -m "y"',
]

ALLOW = [
    'gl_git push "$GL" example-branch:example-branch',
    'gl_git fetch "$GL" \'+refs/heads/main:refs/remotes/origin/main\'',
    'gl_git push --force-with-lease=t "$GL" t:t',
    'git checkout -B t origin/main',
    'git rebase origin/main',
    'GIT_CONFIG_VALUE_0="Authorization: Basic $(printf \'oauth2:%s\' "$TOKEN" | base64 -w0)" timeout 90 git "$@" 2>&1 | sed "s/$TOKEN/***/g"',
    'source ~/token.sh && export GITLAB_TOKEN="$TOKEN" && glab api projects/12345678',
    'pgrep -f git-remote-https',
    'kill 1234',
    'git config core.hooksPath',
    'git config core.hooksPath .githooks',
    'git commit -qam "Fix the frontend port"',
    'git log --oneline -5',
    'kubectl -n gps-tracker get pods',
    'curl -s https://gps.home.example.com/',
    # What stays allowed
    'kubectl get nodes -o wide',
    'kubectl -n gps-tracker get pods,svc',
    'kubectl -n gps-tracker logs deploy/backend --tail=50',
    'kubectl -n gps-tracker describe pod backend-0',
    'kubectl get secrets -A',
    'kubectl -n notes describe secret notes-auth',
    'kubectl -n gps-tracker rollout status deploy/backend',
    'kubectl -n dev apply -f /tmp/test.yaml',
    'kubectl --namespace=dev delete pod x',
    'kubectl -n dev rollout restart deploy/backend',
    "kubectl auth can-i '*' '*' -A",
    'kubectl kustomize clusters/homelab/apps',
    'kubectl apply --dry-run=server -f clusters/homelab/apps/notes/',
    'kubectl get pods -l app=label-printer',
    'helm template check charts/gps-tracker -f charts/gps-tracker/ci/test-values.yaml',
    'helm lint charts/notes',
    'helm -n dev upgrade --install gps charts/gps-tracker',
    'flux get kustomizations',
    'flux -n flux-system get sources git',
    'sops -e -i clusters/homelab/apps/notes/auth.secret.yaml',
    'sh scripts/check-sops.sh --all',
    'git commit -qm "Document kubectl apply -f and sops -d in the runbook"',
    'glab issue update -R example/homelab 71 --label "status::doing"',
    "cat > runbook.md <<'EOF'\nkubectl apply -f x.yaml\nsops -d a.secret.yaml\nssh root@10.20.30.3\nEOF",
    'grep -rn "kubectl delete" architecture/runbooks',
    'ssh rezilli@10.20.10.254 uptime',
    "ssh rezilli@10.20.10.254 'sudo journalctl -u k3s --since -1h | tail -50'",
    'ssh rezilli@10.20.10.253 sudo systemctl status k3s-agent',
    'ssh rezilli@10.20.10.253 sudo crictl ps -a',
    'ssh rezilli@10.20.10.254 "sudo df -h; sudo ip addr; sudo iptables -S"',
    'curl -s https://10.20.10.254:6443/healthz -k',
    'ping -c1 10.20.30.3',
    'terraform -chdir=infra/terraform/edge plan',
    'terraform fmt -check infra/terraform',
    'ansible-playbook --check --diff -i inv.ini site.yml',
    'ansible-lint --offline infra/ansible',
    # Prose in a note, MR or commit message isn't a command (2026-11-28).
    'glab issue note -R example/homelab 101 -m "the \\`kubectl run -it\\` probes\nkubectl run in gps-tracker"',
    "glab mr create --title 'x' --description 'run kubectl delete ns gps-tracker; sops -d a'",
    'git commit -q -m "Explain why\n\nkubectl -n prod apply was wrong"',
    'glab issue create --title "Task 1" --description "$(cat /tmp/body.md)"',
]


# Cases run from a checkout that has main checked out.
_main_scratch = tempfile.TemporaryDirectory()
MAIN_REPO = _main_scratch.name
for args in (["init", "-q", "-b", "main"], ["config", "core.hooksPath", ".githooks"]):
    subprocess.run(["git", "-C", MAIN_REPO, *args], check=True, capture_output=True)

ON_MAIN_BLOCK = [
    'gl_git push "$GL" t:t',
    'git push origin HEAD',
    'git push origin --delete old-topic && git push origin t',
    'git push origin --delete main',
    'git push origin -d master',
    'git push origin :main',
]

ON_MAIN_ALLOW = [
    'git push origin --delete old-topic',
    'timeout 90 git push https://gitlab.com/example/homelab.git -d a b',
    'git switch -c guard-allow-branch-delete origin/main',
    'git status',
]


def blocked(cmd, cwd=REPO):
    event = {"tool_name": "Bash", "tool_input": {"command": cmd}, "cwd": cwd}
    r = subprocess.run([sys.executable, HOOK], input=json.dumps(event),
                       capture_output=True, text=True)
    return r.returncode == 2


def main():
    bad = [("should block", c) for c in BLOCK if not blocked(c)]
    bad += [("should allow", c) for c in ALLOW if blocked(c)]
    bad += [("should block on main", c) for c in ON_MAIN_BLOCK if not blocked(c, MAIN_REPO)]
    bad += [("should allow on main", c) for c in ON_MAIN_ALLOW if blocked(c, MAIN_REPO)]
    for why, c in bad:
        print(f"FAIL {why}: {c}")
    total = len(BLOCK) + len(ALLOW) + len(ON_MAIN_BLOCK) + len(ON_MAIN_ALLOW)
    print(f"{total - len(bad)}/{total} ok")
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
