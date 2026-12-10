<p align="center">
  <img src="docs/logo.svg" alt="bankdir mascot, a gopher holding a gold coin" width="150">
</p>

<h1 align="center">bankdir</h1>

<p align="center">
  IBAN and BIC validation, bank lookup and IBAN generation for Go.<br>
  Registry data refreshed every week from the official sources. No dependencies beyond the standard library.
</p>

<p align="center">
  <a href="https://pkg.go.dev/github.com/hector-finance/bankdir"><img src="https://pkg.go.dev/badge/github.com/hector-finance/bankdir.svg" alt="Go Reference"></a>
  <a href="https://github.com/hector-finance/bankdir/actions/workflows/ci.yml"><img src="https://github.com/hector-finance/bankdir/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="MIT License"></a>
</p>

## Features

- **IBANs of 127 countries**: the 105 countries and territories of the SWIFT IBAN registry
  and 22 that use IBANs without being in it yet (aspirational). Structure, length and check
  digits are validated.
- **National check digits** of 24 countries, including all 104 checksum methods of German banks.
- **Banks by domestic bank code** in 47 countries (about 27,000 bank codes), with names, BICs and
  the codes of merged and closed banks, which stay valid in IBANs.
- **SEPA schemes** a bank takes part in (credit transfer, direct debits), from the Bundesbank
  SCL directory.
- **SEPA reachability**: whether a bank can receive SEPA Credit Transfers, SEPA Instant Credit
  Transfers and SEPA Core and B2B Direct Debits, from the registers of participants of the
  European Payments Council (EPC).
- **Masking** of IBANs for logs and user interfaces (`DE89 **** **** **** **30 00`).
- **Worldwide BIC directory** (package `bicdir`): every BIC of GLEIF's open BIC-to-LEI mapping
  with the legal name, country and city of its institution.
- Building IBANs from bank and account codes, random valid IBANs for tests, and
  `encoding.TextMarshaler`/`TextUnmarshaler` on `IBAN` and `BIC` for JSON and other formats.

## Install

```sh
go get github.com/hector-finance/bankdir
```

Requires Go 1.22 or later.

## Usage

```go
import "github.com/hector-finance/bankdir"

iban, err := bankdir.ParseIBAN("DE89 3704 0044 0532 0130 00", bankdir.WithBBANValidation())
if errors.Is(err, bankdir.ErrInvalidChecksumDigits) { /* ... */ }

iban.BankCode()      // "37040044"
iban.AccountCode()   // "0532013000"
iban.BankName()      // "Commerzbank"
bic, _ := iban.BIC() // COBADEFF
iban.SEPASchemes()   // [B2B COR SCC SCT]
sepa, ok := iban.SEPAReachability() // from the EPC registers of participants
sepa.InstantCreditTransfer          // true: the bank can receive SCT Inst payments
iban.Masked()          // "DE89**************3000", for logs
iban.MaskedFormatted() // "DE89 **** **** **** **30 00", for user interfaces
bankdir.MaskIBAN(input) // masks raw input, valid or not

iban, _ = bankdir.IBANFromComponents("DE", bankdir.Components{
	bankdir.BankCode: "37040044", bankdir.AccountCode: "532013000",
})

bic = bankdir.MustParseBIC("MARKDEF1100")
bic.DomesticBankCodes() // [10000000]

random, _ := bankdir.RandomIBAN(bankdir.RandomOptions{CountryCode: "FR"})
```

```go
import "github.com/hector-finance/bankdir/bicdir"

inst, ok := bicdir.Lookup("BNPAFRPPXXX") // legal name, LEI, country and city of the holder
```

### Bank name lookup

```go
// From an IBAN, with the national bank registry of its country
iban, _ := bankdir.ParseIBAN("DE89 3704 0044 0532 0130 00")
iban.BankName()      // "Commerzbank"
iban.BankShortName() // the short name, where the registry has one
if bank := iban.Bank(); bank != nil {
	bank.Name // the whole record: Name, BIC, BankCode, Status, ...
}

// From a BIC: the banks of the national registry, best match first
bic := bankdir.MustParseBIC("COBADEFF")
bic.BankNames() // [Commerzbank ...]

// From a domestic bank code
for _, bank := range bankdir.BanksByCode("DE", "37040044") {
	fmt.Println(bank.Name, bank.BIC)
}

// Any BIC worldwide: the legal name of its holder, from GLEIF
inst, ok := bicdir.Lookup("BNPAFRPPXXX") // inst.Name == "BNP PARIBAS"
```

The national registries cover 47 countries; for a BIC of another country, `bicdir` gives the
legal name of the institution.

Errors about the input match `ErrInvalid` and their kind with `errors.Is`: `ErrInvalidLength`,
`ErrInvalidStructure`, `ErrInvalidCountryCode`, `ErrInvalidChecksumDigits`,
`ErrInvalidBBANChecksum`, `ErrInvalidBankCode`, ... Where a country has national check digits
that no known algorithm verifies, `WithBBANValidation` accepts them;
`WithStrictNationalChecksum` reports `ErrNationalChecksumNotVerified` instead.

## Packages

| Package | Purpose |
|---|---|
| [`bankdir`](https://pkg.go.dev/github.com/hector-finance/bankdir) | IBANs, BBANs, BICs, bank registry, SEPA schemes, IBAN generation |
| [`bankdir/bicdir`](https://pkg.go.dev/github.com/hector-finance/bankdir/bicdir) | worldwide BIC directory from GLEIF |
| `cmd/bankdir-update` | command that refreshes the registry data |

Everything under `internal/` (the updater, the registry file formats) is private to this module
and may change at any time.

## Memory use

The data is embedded in the binary and parsed only when it is first needed: importing the
packages costs about 80 KB of heap, and each registry is loaded on its first use, the bank
registries one country at a time. Once loaded, the data is kept in pointer-free form (one
string table per registry, records of integer ids, BICs packed into integers and sorted for
binary search), so the garbage collector doesn't scan it.

The first lookup in a registry pays for loading it: up to a few milliseconds for the banks of a
country, tens of milliseconds for `bicdir`. A country that is loading doesn't delay the lookups
of the others. To load everything when the program starts instead, call `bankdir.Preload()`
and, if you use it, `bicdir.Preload()`.

| Registry | Loaded by | Embedded | Heap once loaded |
|---|---|---|---|
| IBAN formats | the first IBAN parsed | 30 KB | 94 KB |
| Country names | the first BIC validated | 5 KB | 23 KB |
| SEPA schemes | the first `SEPASchemes` call | 156 KB | 52 KB |
| SEPA reachability | the first `SEPAReachability` call | 139 KB | 32 KB (3,500 BICs) |
| Banks of one country | the first bank lookup in that country | 4.1 MB for all | 3.5 MB for all 47 countries: UA 1.1 MB, DE 0.5 MB, DK 0.4 MB, most under 0.1 MB |
| `bicdir` | the first `bicdir` call | 4.8 MB | 3.4 MB |

With everything loaded, the heap holds 7.2 MB in fewer than 3,000 objects, and a garbage
collection takes about 0.6 ms (measured with Go 1.24 on amd64). The embedded files add to the
size of the binary, not to the heap, and `bicdir` is only linked into programs that import it.
`go test -bench Load ./...` reports these figures (`retained-B`, `retained-objects`, `gc-ns`).

## Data sources

| Data | Source | Updated |
|---|---|---|
| Banks of AT, BE, CH, CZ, DE, EE, FI, FR, GE, HR, HU, IT, LI, LV, MC, NL, NO, PL, SE, SI, SK, UA | central banks, supervisors and banking associations of each country, see the URLs below | weekly |
| Banks of ES | iban.es, a listing of the banks registered with the Banco de España | weekly |
| Banks of GB, RO | GLEIF BIC-to-LEI mapping (the bank code is the business party prefix of the BIC) | weekly |
| Banks of IE, MT | Bundesbank SCL directory (the bank code is the business party prefix of the BIC) | weekly |
| Banks of LT | Lietuvos bankas (blocks automated downloads) | by hand |
| Banks of AD, AE, BA, BG, CR, CY, DK, GR, IL, IS, KZ, LU, MD, ME, PK, PT, RS, SA, TR | maintained by hand (`data/banks/<cc>.manual.json`) | by hand |
| IBAN formats | SWIFT IBAN registry (blocks automated downloads) and `data/iban.manual.json` | by hand |
| SEPA schemes | Deutsche Bundesbank SCL directory | weekly |
| SEPA reachability (SCT, SCT Inst, SDD Core, SDD B2B) | [EPC registers of participants](https://www.europeanpaymentscouncil.eu/what-we-do/be-involved/register-participants) (CSV exports) | weekly |
| Worldwide BICs | GLEIF BIC-to-LEI mapping and LEI records (CC0) | weekly |
| Country names | ISO 3166-1, from Debian's iso-codes | weekly |

The sources of `cmd/bankdir-update`, as listed by `go run ./cmd/bankdir-update -list`:

| Source | Data | URL |
|---|---|---|
| `at` | Banks of AT (OeNB) | https://www.oenb.at/docroot/downloads_observ/sepa-zv-vz_gesamt.csv |
| `be` | Banks of BE (NBB) | https://www.nbb.be/doc/be/be/protocol/full_list_current.xlsx |
| `ch` | Banks of CH (SIX bank master) | https://api.six-group.com/api/epcd/bankmaster/v3/bankmaster.json |
| `cz` | Banks of CZ (ČNB) | https://www.cnb.cz/cs/platebni-styk/.galleries/ucty_kody_bank/download/kody_bank_CR.csv |
| `de` | Banks of DE (Bundesbank) | https://www.bundesbank.de/de/aufgaben/unbarer-zahlungsverkehr/serviceangebot/bankleitzahlen |
| `ee` | Banks of EE (Pangaliit) | https://www.pangaliit.ee/arveldused/pankade-tunnuskoodid |
| `es` | Banks of ES (iban.es) | https://www.iban.es/bancos/ |
| `fi` | Banks of FI (Finance Finland) | https://www.finanssiala.fi/en/topics/finnish-monetary-financial-institution-identifiers-and-bics/ |
| `fr` | Banks of FR and MC (REGAFI) | https://www.regafi.fr/api/explore/v2.1/catalog/datasets/prd-banque-entites/exports/json |
| `gb` | Banks of GB (GLEIF) | https://mapping.gleif.org/api/v2/bic-lei |
| `ge` | Banks of GE (National Bank of Georgia) | https://nbg.gov.ge/en/payment-system/iban |
| `hr` | Banks of HR (HNB) | https://www.hnb.hr/en/core-functions/payment-system/bank-codes |
| `hu` | Banks of HU (MNB) | https://www.mnb.hu/letoltes/sht.xlsx |
| `it` | Banks of IT (Banca d'Italia) | https://infostat.bancaditalia.it/GIAVAInquiry-public/ng/ |
| `li` | Banks of LI (SIX bank master) | https://api.six-group.com/api/epcd/bankmaster/v3/bankmaster.json |
| `lt` | Banks of LT (Lietuvos bankas, by hand) | https://www.lb.lt/zinynai/branches.aspx |
| `lv` | Banks of LV (Latvijas Banka) | https://www.bank.lv/en/operational-areas/payment-systems/identification-of-bic-by-iban |
| `nl` | Banks of NL (Betaalvereniging) | https://www.betaalvereniging.nl/kennisbank/iban-en-bic/ |
| `no` | Banks of NO (Bits) | https://www.bits.no/document/iban/ |
| `pl` | Banks of PL (NBP) | https://ewib.nbp.pl/plewibnra?dokNazwa=plewibnra.txt |
| `ro` | Banks of RO (GLEIF) | https://mapping.gleif.org/api/v2/bic-lei |
| `se` | Banks of SE (Bankinfrastruktur) | https://www.bankinfrastruktur.se/framtidens-betalningsinfrastruktur/iban-och-svenskt-nationellt-kontonummer |
| `si` | Banks of SI (Banka Slovenije) | https://www.bsi.si/sl/d/seznam-identifikacijskih-oznak-pps |
| `sk` | Banks of SK (NBS) | https://nbs.sk/platby/vseobecne-informacie/ciselniky-a-registre/prevodnik-sk/ |
| `ua` | Banks of UA (NBU) | https://bank.gov.ua/NBU_BankInfo/get_data_branch?json |
| `scl` | SEPA schemes, banks of IE and MT (Bundesbank SCL directory) | https://www.bundesbank.de/scl-directory |
| `epc` | SEPA reachability (EPC registers of participants) | https://www.europeanpaymentscouncil.eu/what-we-do/be-involved/register-participants |
| `gleif` | Worldwide BICs (GLEIF BIC-to-LEI mapping) | https://mapping.gleif.org/api/v2/bic-lei |
| `iban` | IBAN formats (SWIFT IBAN registry, by hand) | https://www.swift.com/standards/data-standards/iban-international-bank-account-number |
| `countries` | Country names (Debian iso-codes) | https://salsa.debian.org/iso-codes-team/iso-codes/-/raw/main/data/iso_3166-1.json |

The data lives in `data/` and `bicdir/data/`, one record per line so that changes are easy to
review, and is embedded into the packages. Bank codes that disappear from a source are kept,
marked as delisted, merged (with their successor) or closed: IBANs carrying them stay in
circulation.

SEPA reachability lists the participants of the EPC registers whose readiness date has come
and that haven't left the scheme. The EPC publishes reference BICs, not routing BICs, so a bank
missing from the registers may still be reachable through another BIC or an intermediary.
Source: European Payments Council, Registers of Participants.

## Updating the data

The [`update-registries`](.github/workflows/update-registries.yml) workflow runs
`cmd/bankdir-update` every Monday and pushes the changes to the `registry-update` branch. Its run
summary lists the changes and the result of `go test`, with a link to open the pull request: GitHub
Actions isn't allowed to open it in this repository. Run it from the Actions tab for some sources
only, or with `force`.

The [`check-registries`](.github/workflows/check-registries.yml) workflow checks every Thursday
that the data on `main` is in sync with the official sources, without changing anything. It
fails, and lists the differences in its summary, when a source has changes that aren't merged
yet or when a source can't be fetched.

Each source is checked before its changes are kept. A source is reverted, and reported in the
pull request, if it fails, has invalid entries (no name, an invalid BIC), would retire more than
5% of the active bank codes at once (or remove 5% of the BICs of a directory), or drops
countries of the IBAN registry. These usually mean that the source changed its layout.

Locally:

```sh
go run ./cmd/bankdir-update -list                  # the sources and their URLs
go run ./cmd/bankdir-update                         # all automatic sources
go run ./cmd/bankdir-update de fr scl               # some
go run ./cmd/bankdir-update -force de               # keep changes that fail the checks
go run ./cmd/bankdir-update -check                  # in sync? exit 0 yes, 3 no, 1 a source failed
go run ./cmd/bankdir-update -input registry.txt iban  # SWIFT "IBAN Registry (TXT)", downloaded in a browser
go run ./cmd/bankdir-update -input branches.xml lt    # https://www.lb.lt/zinynai/branches.aspx
```

Banks of the hand-maintained countries, and corrections or aspirational countries of the IBAN
formats, are edited directly in the `.manual.json` files.

The exit status is 2 if the update couldn't run at all, e.g. the summary couldn't be written.

## Tests

```sh
go test -race ./...
go test -run='^$' -fuzz=FuzzParseIBAN -fuzztime=60s   # or any other Fuzz target
```

The tests cover the checksum methods with ~26,000 recorded cases
(`testdata/vectors.json.gz`), the parsers of every source with fixtures in their layout, the
sanity checks and an end-to-end update against a simulated network. A round-trip test
rebuilds the Bundesbank file from the German registry and checks that the updater reproduces it.
Other tests check the consistency of every embedded IBAN format and bank record, and fuzz
targets check the invariants below on arbitrary input; CI runs each of them on every change,
along with `staticcheck` and `govulncheck`.

## Guarantees and limits

What the package guarantees, and what it doesn't, for use in payment systems:

- **No panics on untrusted input.** Every function that takes a string can be called with any
  input. Errors about the input match `bankdir.ErrInvalid` and one of the `Err*` kinds with
  `errors.Is`. Only the `Must*` functions panic, by design.
- **An accepted IBAN is well-formed.** `ParseIBAN` accepts an IBAN only if its country has an
  IBAN format, its length and BBAN structure match that format and its ISO 7064 MOD 97-10
  check digits are correct (the aliases `00`, `01` and `99` are rejected). The fuzz tests check
  this against an independent big-number implementation, and that any single changed digit or
  swap of two adjacent characters is detected.
- **Strict normalization.** Inputs are normalized by removing whitespace and upper-casing ASCII
  letters only. Characters that Unicode would map to ASCII letters, such as the dotless `ı`
  or the long `ſ`, are rejected rather than folded, so that the stored value is what was
  displayed.
- **A stale registry can be told apart.** An error that only the registry explains (unknown
  country, length or BBAN structure that don't match its format) on an IBAN with valid
  characters, at most 34 characters and correct check digits also matches
  `bankdir.ErrRegistryMismatch`. A caller that lets the bank have the final say can accept
  such an IBAN and monitor it, rather than block a customer until the module is upgraded:

  ```go
  iban, err := bankdir.ParseIBAN(input)
  if errors.Is(err, bankdir.ErrRegistryMismatch) {
  	// Count it per iban.CountryCode() and accept iban.String(); its components are unreliable.
  	err = nil
  }
  ```
- **National check digits are optional.** `WithBBANValidation` also checks the national check
  digits where an algorithm is known; `WithStrictNationalChecksum` fails where the country has
  check digits that no algorithm verifies. Without them, a structurally valid IBAN of a
  non-existent account is accepted: no library can tell whether an account exists.
- **No personal data in errors.** Error messages never repeat an IBAN, an account number,
  a bank code or a BIC. Only country codes are repeated, escaped, so errors can be logged.
- **Safe for concurrent use**, checked with the race detector. Lookups return new records built
  from the registry, so modifying a result never affects other callers. Lookups with unknown
  country codes don't grow any cache.
- **The data is a snapshot.** The bank registries are as current as the last update of the
  module; a bank code missing from them doesn't mean that the IBAN is invalid. Upgrade the
  module regularly, and check the bank with your payment provider before relying on its name
  or BIC. The `bicdir` directory covers the BICs that GLEIF maps to an LEI, not every BIC in
  use.
- **No network access.** The library only reads its embedded data. Only `cmd/bankdir-update`
  goes online, over HTTPS only (redirects included), with bounded response and archive sizes.

See [SECURITY.md](SECURITY.md) to report a vulnerability.

## Credits and license

This library started as a Go port of [schwifty](https://github.com/mdomke/schwifty) by Martin
Domke: the validation logic, the checksum methods, the logic of the source parsers and the
initial data come from it. It is MIT licensed like schwifty; see [LICENSE](LICENSE).

The MIT License covers the code. The registry data is compiled from the sources listed above,
which keep their own terms; [NOTICE.md](NOTICE.md) lists each publisher and the attribution
it asks for. The data is not endorsed by any of them.

Contributions are welcome, see [CONTRIBUTING.md](CONTRIBUTING.md).
