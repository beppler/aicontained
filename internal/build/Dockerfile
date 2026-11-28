FROM docker.io/library/debian:trixie-slim

RUN export DEBIAN_FRONTEND=noninteractive \
    && apt-get update \
    && apt-get upgrade -y \
    && apt-get install -y --no-install-recommends bubblewrap ca-certificates curl make procps tree libatomic1 openssh-client vim \
    && curl -fsSL https://mise.run | MISE_INSTALL_PATH=/usr/local/bin/mise MISE_INSTALL_HELP=0 sh \
    && rm -rf /var/lib/apt/lists/*

# Install the latest versions of some common tools system-wide, in mise's
# system dirs (config /etc/mise, installs /usr/local/share/mise), so users
# can override them with ~/.config/mise or a project mise.toml. The env is
# set for this step only, so at runtime mise uses its default layout. The
# system shims dir is on PATH so tools resolve without shell activation.
# Activate mise in interactive bash only.
RUN mkdir -p /etc/mise \
    && export MISE_DATA_DIR=/usr/local/share/mise MISE_GLOBAL_CONFIG_FILE=/etc/mise/config.toml \
    && mise use -g conda:git@latest conda:git-lfs@latest gh@latest go@latest jq@latest node@lts python@latest ripgrep@latest uv@latest \
    && mise cache clear \
    && chmod -R a+rX /usr/local/share/mise /etc/mise \
    && echo 'eval "$(mise activate bash)"' >> /etc/bash.bashrc

# Set up the default PATH and trusted config paths for all users
ENV PATH="/usr/local/share/mise/shims:$PATH" \
    MISE_TRUSTED_CONFIG_PATHS=/workspace

# --- claude

# Install with a temporary HOME so nothing lands in /root (the launcher
# bind-mounts a host dir over it), then copy the self-contained binary
# to /usr/local/bin.
RUN export HOME=/tmp/claude-home \
    && export PATH="$HOME/.local/bin:$PATH" \
    && mkdir -p "$HOME" \
    && curl -fsSL https://claude.ai/install.sh | bash \
    && install -m 0755 "$(readlink -f "$HOME/.local/bin/claude")" /usr/local/bin/claude \
    && rm -rf "$HOME"

ENV DISABLE_AUTOUPDATER=1
ENV IS_SANDBOX=1

# --- codex

# The installer keeps the real files under $CODEX_HOME and only symlinks
# /usr/local/bin/codex to them. The launcher bind-mounts a host dir over /root,
# so install the payload outside of it (CODEX_HOME is set for this step only,
# so runtime config/auth still lands in /root/.codex).
RUN curl -fsSL https://chatgpt.com/codex/install.sh | CODEX_HOME=/opt/codex CODEX_INSTALL_DIR=/usr/local/bin sh

# --- copilot

RUN curl -fsSL https://gh.io/copilot-install | bash

# --- agy

RUN curl -fsSL https://antigravity.google/cli/install.sh | bash -s -- --dir /usr/local/bin

ENV AGY_CLI_DISABLE_AUTO_UPDATE=true

# --- opencode

# Install with a temporary HOME so nothing lands in /root (the launcher
# bind-mounts a host dir over it), then copy the self-contained binary
# to /usr/local/bin. The v2 installer ships OpenCode 2 (the @opencode/cli
# line); the plain installer at opencode.ai/install only installs OpenCode 1.
RUN export HOME=/tmp/opencode-home \
    && mkdir -p "$HOME" \
    && curl -fsSL https://opencode.ai/v2/install | bash -s -- --no-modify-path \
    && install -m 0755 "$HOME/.opencode/bin/opencode" /usr/local/bin/opencode \
    && rm -rf "$HOME"

ENV OPENCODE_DISABLE_AUTOUPDATE=true

# --- pi

# Install with a temporary HOME so the npm cache doesn't land in /root (the
# launcher bind-mounts a host dir over it), then link the launcher script to
# /usr/local/bin. The npm bin is a stub that loads its bundle from beside
# itself inside the package, so it must stay linked, not copied out; npm's
# global install lives in mise's data dir, inside the image, and npm
# prefix -g is its bin root (not on PATH at build time).
RUN export HOME=/tmp/pi-home \
    && mkdir -p "$HOME" \
    && npm install -g --ignore-scripts @earendil-works/pi-coding-agent \
    && ln -s "$(readlink -f "$(npm prefix -g)/bin/pi")" /usr/local/bin/pi \
    && rm -rf "$HOME"

ENV PI_SKIP_VERSION_CHECK=1

# No ENTRYPOINT: the launcher picks the tool with --entrypoint.
