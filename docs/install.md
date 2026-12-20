# Install with Helm

For a quick look without Kubernetes, see "Try it locally" in the
[README](../README.md). Otherwise install the pod with the chart in
`deploy/helm/assistants`.

```sh
kubectl create secret generic assistants-keys \
  --from-literal=password="$(openssl rand -base64 24)" \
  --from-literal=ollama-api-key="$OLLAMA_API_KEY"

helm install assistants deploy/helm/assistants \
  --set image.repository=registry.example.org/assistants --set image.tag=0.6.0 \
  --set secret.existingSecret=assistants-keys \
  --set persistence.enabled=true \
  --set ingress.enabled=true --set 'ingress.hosts[0]=assistants.example.org'
```

Build and push the image first (`just image`, then tag and push). See
`deploy/helm/assistants/values.yaml` for the rest: basic auth with
Traefik, existing volume claims, budget, time zone. Leave
`networkPolicy.enabled` on, and use a CNI that enforces it.

There is one login: the password. Put the server behind TLS. Wrong
guesses are throttled (ten tries, then one every six seconds per source),
so a password of your own choosing is fine; a reverse proxy login in
front of it is possible and works with all clients, but not needed.

## Android browser approval alerts

With the browser enabled, add `ASSISTANTS_CONFIRM_PUSH_ORIGIN` to the
chart's server `env` and set it to the HTTPS origin of your ntfy relay.
The Assistants server needs network access to that origin. Set the same default server in the ntfy Android app and enable its
UnifiedPush distributor. If ntfy denies anonymous requests by default,
allow publishing to its UnifiedPush topics as described in the
[ntfy distributor setup](https://unifiedpush.org/users/distributors/).
Select **Browser approval alerts** in Assistants settings and pick ntfy.
The app asks for Android notification permission at that point.

A notification contains no bot, site, or chat details. Tap it to load the
approvals that are still waiting. The server bounds an alert's lifetime
to the approval window, and the phone drops it if it arrives after
expiry. Android's system **Force stop** can prevent delivery until the
app is opened again.
