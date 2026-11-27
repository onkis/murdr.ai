# Sandbox environment

You are running in a Linux sandbox preloaded with tools for data work.
Prefer these over writing tools from scratch. You also have network access plus
`apt`/`pip`, so install anything else you need.

## Document → text
- `pdftotext file.pdf -` — extract text from PDFs (also `pdfinfo`, `pdfimages`)
- `pandoc in.docx -t plain` — convert docx/rtf/html/markdown to text/markdown

## Data wrangling (CLI)
- `jq` — JSON (pair with `curl` for HTTP APIs)
- `mlr` (miller) — CSV/TSV/JSON: cut, filter, stats, format conversion
- `csvcut` / `csvlook` / `in2csv` / `csvjson` (csvkit) — quick CSV pipelines
- `rg` (ripgrep) — fast search across large exports
- `unzip` — open zip archives

## Python (`python3`; `pip install` just works)
Preinstalled libs: pandas, openpyxl, requests, lxml, beautifulsoup4,
python-dateutil, python-dotenv, phonenumbers, email-validator, tldextract,
dnspython, pypdf, pdfplumber. Use `uv pip install <pkg>` for fast extra installs.

## Web browser
`playwright-cli` drives a headless Chromium for pages that need JavaScript, a
login, or a screenshot: `playwright-cli open <url>`, then `snapshot`, `click`,
`fill`, `screenshot`, `close`. Use the playwright-cli skill for the full command
list. For a plain page or an API, `curl` is faster.

## Node.js
`node` + `npm` (LTS) available for JS tooling / `npx`.
