# Third-party licenses and notices

Dot’s source is Apache-2.0. Dependencies retain their own licenses; this file does not relicense them. The files below are copied verbatim from the selected Go module versions for the Linux amd64 CGO-disabled CLI build. Additional tooling, test images and future distributions must include their applicable notices. Recheck this inventory when dependencies or release toolchain change.

| Go module | Version | Original license / notices |
|---|---|---|
| github.com/dustin/go-humanize | `v1.1.0` | [LICENSE](third_party/licenses/github.com/dustin/go-humanize/LICENSE) |
| github.com/google/uuid | `v1.6.0` | [LICENSE](third_party/licenses/github.com/google/uuid/LICENSE) |
| github.com/jackc/pgpassfile | `v1.0.0` | [LICENSE](third_party/licenses/github.com/jackc/pgpassfile/LICENSE) |
| github.com/jackc/pgservicefile | `v0.0.0-20240606120523-5a60cdf6a761` | [LICENSE](third_party/licenses/github.com/jackc/pgservicefile/LICENSE) |
| github.com/jackc/pgx/v5 | `v5.13.0` | [LICENSE](third_party/licenses/github.com/jackc/pgx/v5/LICENSE) |
| github.com/remyoudompheng/bigfft | `v0.0.0-20230129092748-24d4a6f8daec` | [LICENSE](third_party/licenses/github.com/remyoudompheng/bigfft/LICENSE) |
| golang.org/x/sys | `v0.51.0` | [LICENSE](third_party/licenses/golang.org/x/sys/LICENSE), [PATENTS](third_party/licenses/golang.org/x/sys/PATENTS) |
| golang.org/x/text | `v0.41.0` | [LICENSE](third_party/licenses/golang.org/x/text/LICENSE), [PATENTS](third_party/licenses/golang.org/x/text/PATENTS) |
| modernc.org/libc | `v1.80.1` | [AUTHORS](third_party/licenses/modernc.org/libc/AUTHORS), [LICENSE](third_party/licenses/modernc.org/libc/LICENSE), [LICENSE-3RD-PARTY.md](third_party/licenses/modernc.org/libc/LICENSE-3RD-PARTY.md) |
| modernc.org/mathutil | `v1.7.1` | [AUTHORS](third_party/licenses/modernc.org/mathutil/AUTHORS), [LICENSE](third_party/licenses/modernc.org/mathutil/LICENSE) |
| modernc.org/memory | `v1.12.1` | [AUTHORS](third_party/licenses/modernc.org/memory/AUTHORS), [LICENSE](third_party/licenses/modernc.org/memory/LICENSE), [LICENSE-GO](third_party/licenses/modernc.org/memory/LICENSE-GO), [LICENSE-LOGO](third_party/licenses/modernc.org/memory/LICENSE-LOGO), [LICENSE-MMAP-GO](third_party/licenses/modernc.org/memory/LICENSE-MMAP-GO) |
| modernc.org/sqlite | `v1.64.0` | [AUTHORS](third_party/licenses/modernc.org/sqlite/AUTHORS), [LICENSE](third_party/licenses/modernc.org/sqlite/LICENSE), [LICENSE-3RD-PARTY.md](third_party/licenses/modernc.org/sqlite/LICENSE-3RD-PARTY.md), [LICENSE-SQLITE](third_party/licenses/modernc.org/sqlite/LICENSE-SQLITE), [LICENSE-SQLITE_VEC](third_party/licenses/modernc.org/sqlite/LICENSE-SQLITE_VEC) |

Go standard library: [LICENSE](third_party/licenses/go-standard-library/LICENSE) and [PATENTS](third_party/licenses/go-standard-library/PATENTS) from the local Go 1.26 toolchain. Verify notices against the exact pinned release compiler before distributing binaries.

The SQLite and libc modules contain upstream third-party material; preserve the original `LICENSE-3RD-PARTY.md`, SQLite public-domain notice and other included notices. The module graph can contain test/build-only dependencies not linked into Dot; project code is not sublicensing those dependencies. No production container is distributed by this repository.
