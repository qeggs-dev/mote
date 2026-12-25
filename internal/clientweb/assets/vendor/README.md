# Vendored third-party assets

## KaTeX 0.19.1

- File: `katex.min.js` (`dist/katex.min.js` from the `katex` npm package, <https://katex.org>).
- License: MIT — full text in `katex.LICENSE.txt` (Copyright (c) 2013-2020 Khan Academy and other contributors).
- Source: npm package `katex@0.19.1`; file copied unmodified. SHA-256: `FA140498B8CFC8302CBE5E7CB1BDBC1F952BC38B3FA258EDE09E73EDBF9A74BC`.
- Usage: loaded by `page.html` (same-origin, cookie-protected) before `app.js`; `app.js` calls
  `katex.render(tex, element, { output: 'mathml', throwOnError: true, trust: false })`.
- Only KaTeX's native MathML output is used. Its stylesheets and webfonts are deliberately not
  vendored or loaded: MathML typesets with the browser's built-in math fonts, so the WebUI needs
  no webfont files, no `font-src` CSP allowance and no inline styles. No CDN or network access is
  used at runtime.
