# Contributing to Dot

Dot is an Apache-2.0 open-source infrastructure project. Contributions should keep the core generic and preserve authoritative history, exact transaction/recovery contracts, authorization and integrity checks. Deployment-specific runbooks, real customer data, credentials and private application material belong outside this repository.

## Development workflow

1. Discuss a substantial contract or architecture change in a GitHub issue before implementing it. Keep the change focused; retain historical evidence when superseding a design.
2. Fork or use a branch and open a pull request against `main`. Explain the problem, design choice, test evidence, known limits and compatibility impact. Include only material you have the right to contribute under the project license. Preserve third-party copyright and license notices.
3. Format Go code with `gofmt`, check `go vet ./...`, and run the applicable `go test ./...` tests. Tests requiring explicit Linux/ext4/PostgreSQL/OpenSSH fixtures are skipped without the corresponding disposable environment; a skipped test is not a pass. The regular GitHub-hosted CI checks the pinned toolchain, independent golden vectors, disposable PG/TLS/SSH and short end-to-end regression. Ordinary forks run subject to GitHub's approval policy.
4. Use the public synthetic fixtures. Never include secrets, internal data, dumps, private keys, private endpoint details or consumer-only review inputs. Report vulnerabilities privately according to [SECURITY.md](SECURITY.md), not in public issues.

Performance calibration and long acceptance are deliberately explicit gates, not every pull request. The current scope is documented in [ROADMAP](docs/ROADMAP.md). Do not weaken security, durability, authorization or independent correctness assertions to obtain a passing benchmark. Release or deployment approval is separate from a merged PR.
