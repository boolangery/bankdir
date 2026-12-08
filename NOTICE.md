# Notices

## Code

bankdir is released under the MIT License, see [LICENSE](LICENSE). It started as a Go port of
[schwifty](https://github.com/mdomke/schwifty) (MIT License, Copyright (c) 2021 Martin Domke):
the validation logic, the checksum methods, the logic of the source parsers, the initial data
and the recorded test vectors (`testdata/vectors.json.gz`) come from it.

## Data

The MIT License covers the code of this repository. The registry data in `data/` and
`bicdir/data/` is compiled from the sources below, which remain the property of their
publishers and are subject to their own terms. Check those terms before redistributing the
data on its own or using it beyond what they allow.

| Data | Publisher | Terms |
|---|---|---|
| IBAN formats (`data/iban.json`) | SWIFT, IBAN Registry | SWIFT's website terms of use; no license for the registry is published (see below) |
| SEPA schemes (`data/scl.json`), banks of IE and MT | Deutsche Bundesbank, SCL directory | Source: Deutsche Bundesbank |
| Banks of DE | Deutsche Bundesbank, Bankleitzahlendatei | Source: Deutsche Bundesbank |
| SEPA reachability (`data/epc.json`) | European Payments Council, Registers of Participants | Source: European Payments Council |
| Worldwide BICs (`bicdir/data/bics.json`), banks of GB and RO | GLEIF, BIC-to-LEI mapping and LEI records | CC0 1.0 |
| Country names (`data/countries.json`) | Debian iso-codes (ISO 3166-1 names) | iso-codes is distributed under the LGPL 2.1 or later |
| Banks of AT | Oesterreichische Nationalbank | the publisher's terms |
| Banks of BE | Nationale Bank van België / Banque Nationale de Belgique | the publisher's terms |
| Banks of CH and LI | SIX Interbank Clearing, Bank Master | SIX's terms of use; no license for the Bank Master is published (see below) |
| Banks of CZ | Česká národní banka | the publisher's terms |
| Banks of EE | Eesti Pangaliit | the publisher's terms |
| Banks of ES | iban.es (listing of the banks registered with the Banco de España) | no terms published (see below) |
| Banks of FI | Finanssiala | the publisher's terms |
| Banks of FR and MC | ACPR, REGAFI | the publisher's terms |
| Banks of GE | National Bank of Georgia | the publisher's terms |
| Banks of HR | Hrvatska narodna banka | the publisher's terms |
| Banks of HU | Magyar Nemzeti Bank | the publisher's terms |
| Banks of IT | Banca d'Italia | the publisher's terms |
| Banks of LT | Lietuvos bankas | the publisher's terms |
| Banks of LV | Latvijas Banka | the publisher's terms |
| Banks of NL | Betaalvereniging Nederland | the publisher's terms |
| Banks of NO | Bits AS | the publisher's terms |
| Banks of PL | Narodowy Bank Polski | the publisher's terms |
| Banks of SE | Bankinfrastruktur i Sverige | the publisher's terms |
| Banks of SI | Banka Slovenije | the publisher's terms |
| Banks of SK | Národná banka Slovenska | the publisher's terms |
| Banks of UA | National Bank of Ukraine | the publisher's terms |
| Banks in `data/banks/*.manual.json`, `data/iban.manual.json` | maintained by hand, partly from schwifty | MIT License, as the code |

`go run ./cmd/bankdir-update -list` prints the URL of each source.

Three sources publish no license for their data:

- **SWIFT IBAN Registry.** The swift.com terms of use grant a right to download and use its
  materials within the user's own organisation. bankdir keeps only the facts needed to
  validate IBANs (length, BBAN structure and the position of each code per country), not the
  registry document, as schwifty and other open-source libraries have done for years.
- **SIX Bank Master.** It is a free public download, but SIX's general terms of use reserve
  the content of its website and publish no specific terms for the Bank Master.
- **iban.es.** The site publishes no terms of use; bankdir keeps only the bank codes, BICs and
  names, which the banks are registered under with the Banco de España.

If you publish one of these sources and want its data removed or credited differently, open
an issue and it will be done promptly.

The data is provided as is, without warranty, and is not endorsed by any of its publishers.
It is a snapshot: confirm the bank and the reachability of an account with your payment
provider before relying on it.
