# Using this template

This file only matters before you've initialized a new project. It's deleted automatically by `scripts/init-template.sh` once you're done with it.

## What's in the box

- Go 1.25 + chi backend, React 18 + TypeScript + Vite frontend, SQLite via sqlc.
- A working example resource (`items`) wired end-to-end (DB → repository → service → handler → API → frontend page) so you can see the whole pattern before you replace it.
- `Dockerfile` (3-stage build), `fly.toml`, and `.github/workflows/{ci.yml,fly-deploy.yml}` already configured.

## Bootstrap steps

1. **Create your repo from this template.**
   - On GitHub: click "Use this template" on this repo (requires it to be marked as a template repo in GitHub settings), or:
   - `gh repo create my-app --template <you>/go-fly-template --private --clone`

2. **Clone and enter it** (skip if `gh repo create --clone` already did this):
   ```bash
   git clone git@github.com:you/my-app.git
   cd my-app
   ```

3. **Run the init script.** This replaces the `__PROJECT_NAME__` / `__MODULE_PATH__` placeholder tokens across the repo (go.mod, Go imports, Makefile, Dockerfile, fly.toml, package.json, README) and then deletes itself and this file:
   ```bash
   ./scripts/init-template.sh my-app --module-org github.com/you
   ```
   Run with no arguments to be prompted interactively instead. If you omit `--module-org`, the script tries to infer it from `git remote origin`.

4. **Review and commit the result:**
   ```bash
   git status
   git add -A && git commit -m "Initialize project from go-fly-template"
   ```

5. **Install frontend deps and run locally:**
   ```bash
   cd web && npm install && cd ..
   make dev
   ```
   Open http://localhost:5173 — you should be able to create, list, and delete an Item. This proves the full stack (frontend → API → SQLite) works before you start changing anything.

6. **Provision the Fly.io app** (one-time, matches what's in `fly.toml`):
   ```bash
   fly launch --no-deploy
   # or, if you'd rather do it by hand:
   fly apps create my-app
   fly volumes create my_app_data --region lax --size 1
   ```

7. **Set the deploy secret** on the new GitHub repo so `fly-deploy.yml` can deploy:
   ```bash
   gh secret set FLY_API_TOKEN --body "$(fly auth token)"
   ```

8. **Push to `main`.** `fly-deploy.yml` deploys automatically; `ci.yml` (go vet/build/test + frontend typecheck/build) runs on every PR.

## What the init script actually does

It's a plain bash script (`scripts/init-template.sh`) — no external tooling. It:
- Derives a Go module path, binary name, Fly app name, Fly volume name, and SQLite filename from the project name you give it.
- Greps the repo for the `__PROJECT_NAME__` and `__MODULE_PATH__` tokens and substitutes them in place.
- Fly volume names can't contain hyphens, so it separately fixes up just the `fly.toml` volume `source` field to use underscores.
- Refuses to run twice (checks whether `go.mod` still has the placeholder) unless you pass `--force`.
- Deletes itself and `TEMPLATE.md` when done, unless you pass `--keep-script`.

## Next steps once initialized

Read the (now-customized) `README.md` for the project's actual documentation, and see the "Adding a New Resource" section for how to replace the `items` example with your real domain.

Adding branch protection that requires `ci.yml` to pass before merging to `main` is a natural follow-up, not set up by default.
