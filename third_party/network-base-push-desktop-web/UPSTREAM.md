# Upstream

PaiCo namespace adaptation of `network-base@227d669`, `push-platform/sdk/desktop-web`. Local builds use this directory; no private Git/SSH dependency.

Local integration patch: explicitly sends sandbox=false for web_local device registrations, matching the Skiff device contract. Source projection is checked against the mirror.
