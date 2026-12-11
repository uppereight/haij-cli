<!-- Prepended to every release's generated notes by .github/workflows/release.yml.
     Empty it (keep the file) once nothing here applies: the 0.14 paragraph after
     0.14.0 is out. -->
**Breaking in 0.14:** `--legacy-envelope` and `HAIJ_LEGACY_ENVELOPE` are gone (#41). A list
command's `--json` puts the list at `data` and its paging at `meta` (`jq '.data[]'`,
`.meta.has_more`, `.meta.next_cursor`), as it has since 0.13.0; the pre-0.13 shape
(`.data.data[]`, `.data.forms[]`) is no longer available. `--legacy-envelope` is now refused
(exit 2, `invalid_flag`) and `HAIJ_LEGACY_ENVELOPE=1` only prints a warning.
