# Releasing Plewtus

A release is one pushed tag. `.github/workflows/release.yml` then:

1. **build:** GoReleaser cross-compiles `plewtus` (CGO off) for macOS arm64/x64, Linux arm64/x64 and Windows x64, with `config.Version` set from the tag (`v0.1.0` -> `0.1.0`).
2. **smoke:** on Linux (x64, arm64), macOS and Windows, runs each binary and the npm packages built from it (`npm/scripts/smoke.mjs`): `plewtus version`, an MCP handshake and `tools/list` over stdio, exit codes and SIGTERM.
3. **release:** publishes the GitHub release (archives, `checksums.txt`) and pushes the Homebrew cask to `7Eshaan/homebrew-tap`.
4. **npm:** publishes `plewtus` and the five `plewtus-<os>-<cpu>` packages with trusted publishing (OIDC) and provenance.
5. **images:** pushes `ghcr.io/7eshaan/plewtus` and `ghcr.io/7eshaan/plewtus-frontend` for linux/amd64 and linux/arm64, tagged with the version (`0.1.0`), the minor line (`0.1`) and `latest`; from 1.0 on, also the major (`1`).

A tag with a prerelease suffix (`v0.2.0-rc.1`) is released as a GitHub prerelease, goes to npm's `next` tag, skips the Homebrew cask and does not move `latest` or the minor and major image tags.

CI (`ci.yml`) runs the same packaging and smoke test for one platform per OS on every pull request.

## Cut a release

```bash
git switch main && git pull
git tag -a v0.1.0 -m "v0.1.0"
git push origin v0.1.0
```

## Try it locally

```bash
goreleaser check
goreleaser release --snapshot --clean            # everything in dist/, nothing published
node npm/scripts/stage.mjs --artifacts dist      # npm packages in npm/dist/
node npm/scripts/smoke.mjs --version "$(node -p 'require("./dist/metadata.json").version')" --npm npm/dist
```

## One-time setup

### Homebrew tap

1. Create the public repository `7Eshaan/homebrew-tap` with a `main` branch (an initial README is enough).
2. Create a fine-grained personal access token with **Contents: Read and write** on that repository only.
3. Add it to this repository as the Actions secret `HOMEBREW_TAP_GITHUB_TOKEN`.

Until the secret exists, releases skip the cask (GoReleaser still writes it to `dist/homebrew/`).

### npm (first publish is by hand)

npm trusted publishing is configured per package, and a package must exist before it can be configured. So the first version of each of the six packages is published from your machine, after the first tag's GitHub release exists:

```bash
npm login                                          # an account with 2FA enabled
node npm/scripts/stage.mjs --release v0.1.0        # downloads the release archives, checks checksums.txt
node npm/scripts/publish.mjs                       # platform packages first, then plewtus
```

Then add a trusted publisher to each package (`plewtus`, `plewtus-darwin-arm64`, `plewtus-darwin-x64`, `plewtus-linux-arm64`, `plewtus-linux-x64`, `plewtus-win32-x64`): on npmjs.com under the package's **Settings → Trusted publishing → GitHub Actions**, with organization or user `7Eshaan`, repository `Plewtus` and workflow `release.yml`; or with npm 11.15 or later:

```bash
for p in plewtus plewtus-darwin-arm64 plewtus-darwin-x64 plewtus-linux-arm64 plewtus-linux-x64 plewtus-win32-x64; do
  npm trust github "$p" --repo 7Eshaan/Plewtus --file release.yml --allow-publish --yes
done
```

The first tag's **npm** job fails, because no trusted publisher exists yet; after the steps above, re-run it from the Actions page and it skips the versions already published. Later tags publish without any token. Optionally, then set each package to **Require two-factor authentication and disallow tokens** under Settings → Publishing access.

### GHCR

The first release creates both image packages as private. On GitHub, open each package (your profile → **Packages** → `plewtus`, `plewtus-frontend`) → **Package settings** → **Change visibility** → Public, so `docker pull` and `docker-compose.ghcr.yml` work without logging in.
