# Vani static site

The landing page and API documentation for Vani. Built with Astro; output is plain static HTML,
CSS, and a small progressive-enhancement script.

This folder is independent of the Vani Docker stack. It is not part of `compose.yaml` and is not
copied into the backend image.

## Develop

```bash
npm install
npm run dev
```

## Build

```bash
npm run build
# output: dist/
```

## Deploy to GitHub Pages

This site is configured for the custom domain **`vani.shivzee.in`**.

The repository includes:

- `web/public/CNAME` containing `vani.shivzee.in`
- `.github/workflows/pages.yml`, which builds `web/` and deploys the artifact to Pages
- `web/public/.nojekyll`, so Astro's `_astro/` assets are served

### GitHub settings

1. Repository **Settings → Pages**.
2. Set **Source** to **GitHub Actions**.
3. Set **Custom domain** to `vani.shivzee.in`.
4. Enable **Enforce HTTPS** once DNS is verified.

### DNS

Create a CNAME record for the subdomain:

```text
vani  →  shivam1608.github.io
```

### Build configuration

The workflow builds with the domain at the root:

```bash
SITE_URL=https://vani.shivzee.in BASE_PATH=/ npm run build
```

If the domain changes, update all three places:

- `web/public/CNAME`
- `SITE_URL` in `.github/workflows/pages.yml`
- the custom domain in repository **Settings → Pages**

For a project page without a custom domain, use
`SITE_URL=https://<user>.github.io BASE_PATH=/vani/` instead.

## Structure

- `src/pages/index.astro` — landing page
- `src/pages/docs/` — Markdown API documentation
- `src/layouts/` — base and docs layouts
- `src/styles/global.css` — site styling
- `public/` — favicon, social image, `.nojekyll`
