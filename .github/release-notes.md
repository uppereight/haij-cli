<!-- Prepended to every release's generated notes by .github/workflows/release.yml.
     Empty it (keep the file) once nothing here applies. Remove the
     --legacy-envelope paragraph in the 0.14 change that removes the flag. -->
**Deprecation:** `--legacy-envelope` and `HAIJ_LEGACY_ENVELOPE` go away in 0.14. Since
0.13.0 a list command's `--json` puts the list at `data` and its paging at `meta`
(`jq '.data[]'`, `.meta.has_more`, `.meta.next_cursor`); the flag and the variable give
the pre-0.13 shape (`.data.data[]`, `.data.forms[]`) back for the 0.13 releases only. Move
scripts off it before upgrading to 0.14.
