# Vendored frontend assets

These files are served from `/static/vendor/` so the application does not depend
on third-party CDNs at runtime.

| Asset | Version | Source | License |
| --- | --- | --- | --- |
| HTMX | 2.0.11 | https://unpkg.com/htmx.org@2.0.11/dist/htmx.min.js | Zero-Clause BSD |
| Alpine.js | 3.17.6 | https://unpkg.com/alpinejs@3.17.6/dist/cdn.min.js | MIT |
| flatpickr | 4.6.13 | https://unpkg.com/flatpickr@4.6.13/dist/ | MIT |
| PDF.js | 6.5.438 | https://unpkg.com/pdfjs-dist@6.5.438/build/ | Apache-2.0 |

License files are kept beside each asset where available.

`templates/views/layout.templ` includes SRI hashes for the local script/style
tags. The PDF.js module is imported as a local ES module; browsers do not support
SRI on module import specifiers, so it is protected by being same-origin and by
the CSP.

Update this file and the SRI hashes whenever an asset version changes.
