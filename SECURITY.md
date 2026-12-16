# Security policy

Dot is an engineering preview. No version is currently advertised as a supported stable production release. Review the applicable [design contracts](docs/dd/README.md) and [engineering evidence](docs/ROADMAP.md) before using it with valuable data.

## Reporting a vulnerability

Please do **not** publish an exploitable vulnerability, credential, private key, customer data or proof of compromise in a public issue, pull request or CI log. If GitHub offers **Report a vulnerability** in this repository's Security tab, use that private form. Otherwise request a private reporting channel from the repository maintainers without posting sensitive details publicly. Include the affected version or commit, impact, minimal synthetic reproduction, and any suggested mitigation. Do not test against systems without authorization.

The maintainers assess reports and coordinate disclosure and fixes. No response-time or release SLA is promised for the preview. Prefer isolated synthetic environments for verification; rotate any exposed real credentials at their source rather than relying on deleting a file or commit.
