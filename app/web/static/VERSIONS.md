# Vendored assets

Served from the Go binary (`go:embed`) so the app works without network access.
Downloaded from jsDelivr (npm packages) and committed as-is.

| File | Package | Version |
|---|---|---|
| htmx.min.js | htmx.org | 2.0.11 |
| htmx-ext-sse.min.js | htmx-ext-sse (dist/sse.min.js) | 2.2.4 |
| alpine.min.js | alpinejs (dist/cdn.min.js) | 3.17.6 |
| bootstrap.css | bootswatch flatly (dist/flatly/bootstrap.min.css) | 5.3.8 |

`app.js` is Job Runner's own client script.
