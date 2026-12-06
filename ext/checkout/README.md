# Checkout Action

Clone a git repository into the workspace with support for public and private repositories.

## Inputs

| Input | Description | Required | Default |
|-------|-------------|----------|---------|
| `repository` | Git repository URL to clone | No | `$GITHUB_REPOSITORY` |
| `ref` | Branch, tag, or commit SHA to checkout | No | `$GITHUB_REF` |
| `path` | Relative path under workspace to clone into | No | `.` |
| `token` | Personal access token (PAT) for private repositories | No | `` |

## Usage

### Public repository

```yaml
- uses: ./ext/checkout
  with:
    repository: https://github.com/owner/public-repo.git
    ref: main
```

### Private repository (GitHub)

```yaml
- uses: ./ext/checkout
  with:
    repository: owner/private-repo  # Short form
    ref: main
    token: ${{ secrets.GITHUB_TOKEN }}
```

### Private repository (GitLab)

```yaml
- uses: ./ext/checkout
  with:
    repository: https://gitlab.com/owner/private-repo.git
    ref: develop
    token: ${{ secrets.GITLAB_TOKEN }}
```

### Clone to subdirectory

```yaml
- uses: ./ext/checkout
  with:
    repository: https://github.com/owner/repo.git
    path: src/vendor/repo
```

### Checkout specific commit

```yaml
- uses: ./ext/checkout
  with:
    repository: https://github.com/owner/repo.git
    ref: a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2  # Full SHA
```

## Authentication

The action supports multiple authentication methods:

- **GitHub**: Uses `x-token:<TOKEN>` format
- **GitLab**: Uses `oauth2:<TOKEN>` format
- **Generic Git hosting**: Uses `x-token:<TOKEN>` format

## Security

- Tokens are never logged or printed
- After cloning, credentials are removed from `.git/config`
- The remote URL is cleaned to prevent token leakage

## Supported URL formats

- HTTPS: `https://github.com/owner/repo.git`
- Short form: `owner/repo` (expands to GitHub HTTPS)
- Full URLs with custom hosts: `https://git.example.com/repo.git`

## Limitations

- SSH URLs (`git@github.com:...`) are not supported with token authentication
- Git submodules are not automatically initialized
- Git LFS is not automatically configured
- Shallow clone only (depth=1) for performance

For advanced features (submodules, LFS, SSH), consider using `actions/checkout@v4`.
