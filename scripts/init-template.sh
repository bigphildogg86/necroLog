#!/usr/bin/env bash
#
# Initializes a new project from this template by substituting the
# __PROJECT_NAME__ and __MODULE_PATH__ placeholder tokens used throughout
# the repo, then removes itself.
#
# Usage:
#   ./scripts/init-template.sh <project-name> [--module-org github.com/you]
#   ./scripts/init-template.sh                 # prompts interactively
#
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

PROJECT_NAME=""
MODULE_ORG=""
FORCE=0
KEEP_SCRIPT=0

usage() {
  cat <<'EOF'
Usage: init-template.sh [project-name] [options]

Options:
  -p, --project-name NAME   Project name (lowercase alphanumeric + hyphens)
      --module-org ORG      Go module org/host, e.g. github.com/you
                             (defaults to parsing `git remote origin`, else prompts)
      --force                Re-run even if the repo looks already initialized
      --keep-script          Don't delete this script (or TEMPLATE.md) when done
  -h, --help                 Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    -p|--project-name) PROJECT_NAME="$2"; shift 2 ;;
    --module-org) MODULE_ORG="$2"; shift 2 ;;
    --force) FORCE=1; shift ;;
    --keep-script) KEEP_SCRIPT=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *)
      if [[ -z "$PROJECT_NAME" ]]; then
        PROJECT_NAME="$1"; shift
      else
        echo "error: unexpected argument '$1'" >&2
        usage >&2
        exit 1
      fi
      ;;
  esac
done

if [[ ! -f go.mod ]]; then
  echo "error: go.mod not found — run this script from the root of a template checkout" >&2
  exit 1
fi

if [[ "$FORCE" -ne 1 ]] && ! grep -q '__MODULE_PATH__' go.mod; then
  echo "error: repo already initialized (or already customized) — go.mod has no __MODULE_PATH__ placeholder." >&2
  echo "       pass --force to re-run anyway." >&2
  exit 1
fi

if [[ -z "$PROJECT_NAME" ]]; then
  read -rp "Project name (lowercase, hyphens ok): " PROJECT_NAME
fi

if [[ ! "$PROJECT_NAME" =~ ^[a-z0-9]+(-[a-z0-9]+)*$ ]]; then
  echo "error: project name must be lowercase alphanumeric with optional hyphens (e.g. 'my-app'), got '$PROJECT_NAME'" >&2
  exit 1
fi

parse_module_org_from_remote() {
  local url host_path org
  url=$(git config --get remote.origin.url 2>/dev/null) || return 1
  [[ -z "$url" ]] && return 1

  if [[ "$url" =~ ^git@([^:]+):(.+)$ ]]; then
    host_path="${BASH_REMATCH[1]}/${BASH_REMATCH[2]}"
  elif [[ "$url" =~ ^https?://([^/]+)/(.+)$ ]]; then
    host_path="${BASH_REMATCH[1]}/${BASH_REMATCH[2]}"
  else
    return 1
  fi

  host_path="${host_path%.git}"
  org="${host_path%/*}"
  [[ -z "$org" || "$org" == "$host_path" ]] && return 1
  echo "$org"
}

if [[ -z "$MODULE_ORG" ]]; then
  if MODULE_ORG=$(parse_module_org_from_remote); then
    echo "Detected module org from git remote: $MODULE_ORG"
  else
    read -rp "Go module org (e.g. github.com/you) [github.com/example]: " MODULE_ORG
    MODULE_ORG="${MODULE_ORG:-github.com/example}"
  fi
fi
MODULE_ORG="${MODULE_ORG%/}"

MODULE_PATH="${MODULE_ORG}/${PROJECT_NAME}"

# ── Substitute placeholder tokens ───────────────────────────────────────────

replace_token() {
  local token="$1" value="$2" f
  # Exclude this script itself — it necessarily contains the literal token
  # strings in its own source (docs, guard check, these very calls), and
  # rewriting them would corrupt it for any future --keep-script run.
  while IFS= read -r f; do
    sed -i.bak "s|${token}|${value}|g" "$f" && rm -f "${f}.bak"
  done < <(grep -rlF --exclude-dir=.git --exclude-dir=scripts -- "$token" .)
}

replace_token '__MODULE_PATH__' "$MODULE_PATH"
replace_token '__PROJECT_NAME__' "$PROJECT_NAME"

# Fly volume names disallow hyphens; fix up the mounts.source line specifically
# (everything else — app name, DB filename, binary name — keeps hyphens as-is).
if [[ -f fly.toml ]]; then
  sed -i.bak -E "/^[[:space:]]*source = /s/-/_/g" fly.toml && rm -f fly.toml.bak
fi

# ── Summary ──────────────────────────────────────────────────────────────────

echo ""
echo "Template initialized:"
echo "  Go module path   : $MODULE_PATH"
echo "  Binary name       : $PROJECT_NAME"
echo "  Fly app name       : $PROJECT_NAME"
echo "  DB filename         : ${PROJECT_NAME}.db"
echo ""
echo "Next steps:"
echo "  git status                          # review the diff"
echo "  git add -A && git commit -m 'Initialize project from go-fly-template'"
echo "  cd web && npm install && cd .."
echo "  make dev"
echo ""

if [[ "$KEEP_SCRIPT" -ne 1 ]]; then
  rm -f TEMPLATE.md
  echo "Removed TEMPLATE.md and this script (scripts/init-template.sh)."
  rm -- "$0"
fi
