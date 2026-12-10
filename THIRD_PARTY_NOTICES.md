# Third-party notices

sealbox is released under the AGPL-3.0 (see [LICENSE](LICENSE)). Two pieces
ship from elsewhere and keep their own terms.

## Passphrase wordlist

`web/src/lib/wordlist.ts` bundles 1,295 words of the dice-generated passphrase
wordlist published by the Electronic Frontier Foundation:

- Source: <https://www.eff.org/files/2016/09/08/eff_short_wordlist_1.txt>
- Licence: Creative Commons Attribution (CC BY). The copyright notice on
  <https://www.eff.org/copyright> states CC BY 4.0 unless noted otherwise.

Changes: the list is joined into one string, and the single entry that carries
a hyphen (`yo-yo`) is left out, because a passphrase separator could split it.
Nothing else differs from the published file. To regenerate the file, take the
words from the URL above rather than editing them by hand.

## Icons

The glyphs in `web/src/lib/Icon.svelte` follow the geometry of
[Lucide](https://lucide.dev), ISC licence.

The interface is built on `@crstian/aurora-ui`, which carries its own notices
in the package's `THIRD_PARTY_NOTICES.md`.
