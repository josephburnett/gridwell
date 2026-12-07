# Vendored highlight.js

Minified browser bundles copied verbatim from the npm package
`@highlightjs/cdn-assets`, loaded by `web/index.html` script tags. The rendered
view colours code through it: a fenced block with a language and a source
file shown rendered (`markdown.Highlighter`, which `client/wasm` binds to
`hljs.highlight`).

| file | from the package | version |
|---|---|---|
| highlight.min.js | `highlight.min.js` (the common languages) | 11.12.0 |
| dockerfile.min.js, protobuf.min.js, dart.min.js | `languages/*.min.js` | 11.12.0 |
| LICENSE | `LICENSE` (BSD-3-Clause) | 11.12.0 |

A file's language is `rpc.CodeLanguage`'s, a name `hljs.getLanguage` knows:
a row there whose language is not in the common bundle needs its
`languages/<name>.min.js` here and a script tag.

To upgrade: `npm pack @highlightjs/cdn-assets@<v>`, copy the files above over
these, update this table, and run `make check-e2e` and `make check-web`.
