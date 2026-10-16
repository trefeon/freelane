# Third-party notices — `app/`

## dsh-our-free-model

Portions of the code under this tree are ported/adapted from
**dsh-our-free-model** — https://github.com/Ebony-Vinyl/dsh-our-free-model

```
MIT License

Copyright (c) 2026 Ebony-Vinyl

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

Files carrying ported behavior state so in their header comment
(`sniff.go`, `effort.go`, `classify.go`, …). Port map and original
reverse-engineering notes: `devdocs/plans/2026-10-17-dsh-port-map.md` (local
dev trail, not committed).

The aggregate provider registry under `internal/providers` comes from the same
origin: its `registry.json` is embedded verbatim, and each row carries its
upstream provenance in its `source` field (`fcc` or `9router`).

The account framework under `internal/channels` is ported from the **channel
pack** vendored inside dsh-our-free-model — **deepseek-harness-codearts**,
https://gitee.com/iJetLi/deepseek-harness-codearts (absorbed commit
`345f0a07b22713c0ae189ca7d8b97ec4f64626c6`, 2026-10-06): its account index,
state document and enable/disable semantics are reconstructed in Go, and each
ported file carries a header naming the source module.

```
MIT License

Copyright (c) 2026 Jet

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```
