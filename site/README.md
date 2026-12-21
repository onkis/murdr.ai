# murdr.ai Landing Page (`site/`)

Static marketing & open-source landing page for [murdr.ai](https://murdr.ai), built with zero build dependencies so it deploys straight to **Cloudflare Pages** (free tier).

## Local preview

```bash
python3 -m http.server 8080 --directory site
```

Open <http://localhost:8080>.

## Deploying on Cloudflare Pages (Free Tier)

1. Push the repository to GitHub (`https://github.com/onkis/murdr.ai`).
2. In the Cloudflare dashboard, open **Workers & Pages → Create → Pages → Connect to Git** and select `onkis/murdr.ai`.
3. Use these build settings:
   - **Production branch:** `master` (or your default branch)
   - **Framework preset:** `None`
   - **Build command:** *(leave blank)*
   - **Build output directory:** `site`
4. Under **Custom domains**, add `murdr.ai` (and optionally `www.murdr.ai` redirecting to `murdr.ai`).

## Deploying on GitHub Pages

`.github/workflows/pages.yml` publishes this directory on every push to `master` that changes it (or when run by hand from the Actions tab).

1. In the repository, open **Settings → Pages** and set **Source** to **GitHub Actions**.
2. Under **Custom domain**, enter `murdr.ai`, and point the domain's DNS at GitHub (four `A` records for the apex, a `CNAME` to `onkis.github.io` for `www`).
3. Once the certificate is issued, tick **Enforce HTTPS**.

GitHub Pages ignores `_headers`, so its headers apply only on Cloudflare Pages. The Content-Security-Policy and referrer policy are repeated as `<meta>` tags in `index.html` and `404.html`, so they hold on GitHub Pages too; `X-Frame-Options`, `frame-ancestors`, `nosniff` and the cache headers cannot be set from a page. Keep the two policies in step when you change one. `404.html` uses root-relative paths, which assume the site is served at the root of its domain (the `murdr.ai` custom domain).

## Adding real screenshots

See [`assets/screenshots/README.md`](assets/screenshots/README.md). Drop your captures into `site/assets/screenshots/` and fill in the `SCREENSHOTS` map at the top of `site/main.js`.
