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

Enable the browser and set `ASSISTANTS_CONFIRM_PUSH_ORIGIN` in the
chart's server `env` to your ntfy relay's HTTPS origin, for example
`https://ntfy.example.org`. The Assistants server needs network access
to that origin. If your relay denies anonymous requests by default,
allow Assistants to publish to the UnifiedPush topics and give the
Android distributor permission to subscribe. [ntfy relay setup](https://unifiedpush.org/users/distributors/ntfy/#restricting-access-with-access-control-lists-acl)

Use the same relay URL in ntfy on the phone and follow the
[Android setup steps](../assistants-android/README.md#browser-approval-alerts).
Push is optional. If the relay is down, pending approvals still appear
in the chat while Assistants is reachable. The server skips failed
push deliveries and sends new alerts when the relay is reachable again.
