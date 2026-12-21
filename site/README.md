# murdr.ai Landing Page (`site/`)

Static marketing & open-source landing page for [murdr.ai](https://murdr.ai), built with zero build dependencies so it deploys straight to **Cloudflare Pages** (free tier).

## Local preview

```bash
python3 -m http.server 8080 --directory site
```

Open <http://localhost:8080>.

## Deploying on Cloudflare Pages (Free Tier)

1. Push the repository to GitHub (`https://github.com/onkis/murder.ai`).
2. In the Cloudflare dashboard, open **Workers & Pages → Create → Pages → Connect to Git** and select `onkis/murder.ai`.
3. Use these build settings:
   - **Production branch:** `master` (or your default branch)
   - **Framework preset:** `None`
   - **Build command:** *(leave blank)*
   - **Build output directory:** `site`
4. Under **Custom domains**, add `murdr.ai` (and optionally `www.murdr.ai` redirecting to `murdr.ai`).

## Adding real screenshots

See [`assets/screenshots/README.md`](assets/screenshots/README.md). Drop your captures into `site/assets/screenshots/` and fill in the `SCREENSHOTS` map at the top of `site/main.js`.
