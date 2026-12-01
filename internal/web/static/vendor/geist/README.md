# Geist (vendored)

- Package: `geist` 1.9.2 from the npm registry (`dist/fonts/geist-sans/Geist-Variable.woff2`,
  `dist/fonts/geist-mono/GeistMono-Variable.woff2`), unmodified, SIL Open Font License 1.1 in `LICENSE.txt`.
- npm integrity of the tarball:
  `sha512-UU1x2q5Khob0+i4csFvXk1Ki4DePdu7xISuXyEcj1tzQMg64oN7Kbuy4e5z5QhcUWbbvOMJNs3ZxYQqpsEMV3w==`
- `SHA256SUMS` lists the files; a test fails when they change without it.
- Used by `ui.css` (`@font-face`), served from `'self'` as the CSP's `font-src` requires (ADR 0035).

Update: download the new tarball, compare its sha512 with `dist.integrity` from
`https://registry.npmjs.org/geist/<version>`, copy the two files and the license, regenerate `SHA256SUMS` and
update this file.
