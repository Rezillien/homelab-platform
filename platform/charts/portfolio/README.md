# portfolio chart (dev copy)

Runs the portfolio image (`portfolio/`, built by CI) in
the cluster, so a build can be looked at on the LAN before the edge VM pins
it. **Production is the edge VM**.

Flux deploys it as the HelmRelease `portfolio-dev` in `dev`
(`platform/clusters/homelab/apps/portfolio-dev/`). To show another build, change
`image.tag` there in an MR. Flux rolls it out on merge.

Defaults: namespace `dev`, host `portfolio.home.example.com` (LAN-only),
restricted Pod Security, read-only root with an in-memory `/tmp`.

## Pull secret (once, by the user)

The registry is private. Create a deploy token with **`read_registry`
only** (*Settings → Repository → Deploy tokens*, e.g. `dev-portfolio`), then
from a terminal. The token goes through stdin, never through argv:

```sh
read -rp 'Deploy token user: ' U; read -rsp 'Deploy token: ' T; echo
printf '{"auths":{"registry.gitlab.com":{"auth":"%s"}}}' "$(printf '%s:%s' "$U" "$T" | base64 -w0)" |
  kubectl -n dev create secret generic gitlab-registry \
    --type=kubernetes.io/dockerconfigjson --from-file=.dockerconfigjson=/dev/stdin
unset U T
```

## By hand (a one-off test of another tag)

Use another release name, so it doesn't fight Flux's `portfolio-dev`, and
another host:

```sh
export HELM_DRIVER=configmap   # the agent can't touch Secrets in dev
helm upgrade --install portfolio-try charts/portfolio -n dev \
  --set image.tag=<tag> --set ingress.host=portfolio-try.home.example.com
kubectl -n dev rollout status deploy/portfolio-try
curl -sI https://portfolio-try.home.example.com/ | head -1   # HTTP/2 200, from HOME
helm uninstall portfolio-try -n dev
```
