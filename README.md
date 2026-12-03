<p align="center">
  <img src="docs/gopher.png" alt="The Go gopher" width="140">
</p>

<h1 align="center">bankdir</h1>

<p align="center">
  IBAN and BIC validation, bank lookup and IBAN generation for Go.<br>
  Registry data refreshed every week from the official sources. No dependencies beyond the standard library.
</p>

<p align="center">
  <a href="https://pkg.go.dev/github.com/boolangery/bankdir"><img src="https://pkg.go.dev/badge/github.com/boolangery/bankdir.svg" alt="Go Reference"></a>
  <a href="https://github.com/boolangery/bankdir/actions/workflows/ci.yml"><img src="https://github.com/boolangery/bankdir/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="MIT License"></a>
</p>

## Features

- **IBANs of 127 countries**: the 105 countries and territories of the SWIFT IBAN registry
  and 22 that use IBANs without being in it yet (aspirational). Structure, length and check
  digits are validated.
- **National check digits** of 24 countries, including all 104 checksum methods of German banks.
- **Banks by domestic bank code** in 47 countries (34,000 bank codes), with names, BICs and
  the codes of merged and closed banks, which stay valid in IBANs.
- **SEPA schemes** a bank takes part in (credit transfer, direct debits), from the Bundesbank
  SCL directory.
- **Worldwide BIC directory** (package `bicdir`): every BIC of GLEIF's open BIC-to-LEI mapping
  with the legal name, country and city of its institution.
- Building IBANs from bank and account codes, random valid IBANs for tests, and
  `encoding.TextMarshaler`/`TextUnmarshaler` on `IBAN` and `BIC` for JSON and other formats.

## Install

```sh
go get github.com/boolangery/bankdir
```

Requires Go 1.22 or later. The root package is named `schwifty`; import it under that name, as below.

## Usage

```go
import schwifty "github.com/boolangery/bankdir"

iban, err := schwifty.ParseIBAN("DE89 3704 0044 0532 0130 00", schwifty.WithBBANValidation())
if errors.Is(err, schwifty.ErrInvalidChecksumDigits) { /* ... */ }

iban.BankCode()      // "37040044"
iban.AccountCode()   // "0532013000"
iban.BankName()      // "Commerzbank"
bic, _ := iban.BIC() // COBADEFF
iban.SEPASchemes()   // [B2B COR SCC SCT]

iban, _ = schwifty.GenerateIBAN("DE", schwifty.Components{
	schwifty.BankCode: "37040044", schwifty.AccountCode: "532013000",
})

bic = schwifty.MustParseBIC("MARKDEF1100")
bic.DomesticBankCodes() // [10000000]

random, _ := schwifty.RandomIBAN(schwifty.RandomOptions{CountryCode: "FR"})
```

```go
import "github.com/boolangery/bankdir/bicdir"

inst, ok := bicdir.Lookup("BNPAFRPPXXX") // legal name, LEI, country and city of the holder
```

Errors match `ErrSchwifty` and their kind with `errors.Is`: `ErrInvalidLength`,
`ErrInvalidStructure`, `ErrInvalidCountryCode`, `ErrInvalidChecksumDigits`,
`ErrInvalidBBANChecksum`, `ErrInvalidBankCode`, ... Where a country has national check digits
that no known algorithm verifies, `WithBBANValidation` accepts them;
`WithStrictNationalChecksum` reports `ErrNationalChecksumNotVerified` instead.

## Packages

| Package | Purpose |
|---|---|
| [`bankdir`](https://pkg.go.dev/github.com/boolangery/bankdir) (`schwifty`) | IBANs, BBANs, BICs, bank registry, SEPA schemes, IBAN generation |
| [`bankdir/bicdir`](https://pkg.go.dev/github.com/boolangery/bankdir/bicdir) | worldwide BIC directory from GLEIF |
| `cmd/schwifty-update` | command that refreshes the registry data |

Everything under `internal/` (the updater, the registry file formats) is private to this module
and may change at any time.

## Data sources

| Data | Source | Updated |
|---|---|---|
| Banks of AT, BE, CH, CZ, DE, EE, ES, FI, FR, GE, HR, HU, IT, LI, LV, MC, NL, NO, PL, SE, SI, SK, UA | central banks and banking associations of each country, see `go run ./cmd/schwifty-update -list` | weekly |
| Banks of GB, RO | GLEIF BIC-to-LEI mapping (the bank code is the institution code of the BIC) | weekly |
| Banks of IE, MT | Bundesbank SCL directory (the bank code is the institution code of the BIC) | weekly |
| Banks of LT | Lietuvos bankas (blocks automated downloads) | by hand |
| Banks of AD, AE, BA, BG, CR, CY, DK, GR, IL, IS, KZ, LU, MD, ME, PK, PT, RS, SA, TR | maintained by hand (`data/banks/<cc>.manual.json`) | by hand |
| IBAN formats | SWIFT IBAN registry (blocks automated downloads) and `data/iban.manual.json` | by hand |
| SEPA schemes | Deutsche Bundesbank SCL directory | weekly |
| Worldwide BICs | GLEIF BIC-to-LEI mapping and LEI records (CC0) | weekly |
| Country names | ISO 3166-1, from Debian's iso-codes | weekly |

The data lives in `data/` and `bicdir/data/`, one record per line so that changes are easy to
review, and is embedded into the packages. Bank codes that disappear from a source are kept,
marked as delisted, merged (with their successor) or closed: IBANs carrying them stay in
circulation.

## Updating the data

The [`update-registries`](.github/workflows/update-registries.yml) workflow runs
`cmd/schwifty-update` every Monday and opens a pull request with the changes and the result of
`go test`. Run it from the Actions tab for some sources only, or with `force`.

Each source is checked before its changes are kept. A source is reverted, and reported in the
pull request, if it fails, has invalid entries (no name, an invalid BIC), would retire more than
5% of the active bank codes at once (or remove 5% of the BICs of a directory), or drops
countries of the IBAN registry. These usually mean that the source changed its layout.

Locally:

```sh
go run ./cmd/schwifty-update -list                  # the sources and their URLs
go run ./cmd/schwifty-update                         # all automatic sources
go run ./cmd/schwifty-update de fr scl               # some
go run ./cmd/schwifty-update -force de               # keep changes that fail the checks
go run ./cmd/schwifty-update -input registry.txt iban  # SWIFT "IBAN Registry (TXT)", downloaded in a browser
go run ./cmd/schwifty-update -input branches.xml lt    # https://www.lb.lt/zinynai/branches.aspx
```

Banks of the hand-maintained countries, and corrections or aspirational countries of the IBAN
formats, are edited directly in the `.manual.json` files.

## Tests

```sh
go test -race ./...
```

The tests cover the checksum methods with ~26,000 recorded cases
(`testdata/vectors.json.gz`), the parsers of every source with fixtures in their layout, the
sanity checks and an end-to-end update against a simulated network. A round-trip test
rebuilds the Bundesbank file from the German registry and checks that the updater reproduces it.

## Credits and license

This library started as a Go port of [schwifty](https://github.com/mdomke/schwifty) by Martin
Domke: the validation logic, the checksum methods, the logic of the source parsers and the
initial data come from it. It is MIT licensed like schwifty; see [LICENSE](LICENSE).

The Go gopher was designed by [Renee French](https://reneefrench.blogspot.com/) and is
licensed under [Creative Commons Attribution 4.0](https://creativecommons.org/licenses/by/4.0/)
([go.dev/blog/gopher](https://go.dev/blog/gopher)).
