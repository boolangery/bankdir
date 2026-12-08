# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately with GitHub's
[private vulnerability reporting](https://github.com/hector-finance/bankdir/security/advisories/new),
not in a public issue. Include the version (or commit), the input that triggers the problem
and its impact. You'll get an answer within a week.

Examples of what counts: a panic, a hang or excessive memory use on some input; an invalid
IBAN or BIC that is accepted, or a valid one that is rejected; registry data that was
tampered with; a weakness of the updater or of the workflows.

## Supported versions

Only the latest release gets fixes. The registry data is updated weekly, so stay on a recent
version.

## Design notes

- The library has no dependencies besides the Go standard library, and no network access.
- `cmd/bankdir-update` only fetches over HTTPS, bounds the size of responses and archives,
  and rejects updates that fail its sanity checks. Its changes are proposed in a pull request
  for review, never pushed directly.
- The workflows pin third-party actions to commit SHAs, run with read-only permissions by
  default and don't keep the checkout credentials.
