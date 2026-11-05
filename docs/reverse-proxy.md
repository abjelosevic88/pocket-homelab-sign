# Reverse proxy

Set `BASE_URL` to the address of the app and `SECURE_COOKIES=true` behind HTTPS. See [deploy/reverse-proxy/Caddyfile](../deploy/reverse-proxy/Caddyfile). `/api/*` is reachable for Homepage widgets, shortcuts and linked apps; they send their own bearer token.

## Signing from outside

The people who sign usually have no account and are not on your network. Two ways to let them in:

- **Everything public**: put the app itself on the internet. Simple, but the login page and the API are out there too.
- **Only the signing pages public** (recommended): set `PUBLIC_PORT` (for example 8081). A second listener starts that serves ONLY the signing pages (`/s/…`, `/t/…`, `/check`) and their API (`/api/v1/public/…`) — no login, no owner API, no settings. Publish just that port (a Cloudflare Tunnel, a separate vhost) and set `PUBLIC_URL` to its address, so new signing links point there. The app itself stays private.

```
sign-public.example.com {
	reverse_proxy pocket-sign:8081
}
```
