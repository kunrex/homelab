FROM ubuntu:24.04

# Set common environment variables
ENV DEBIAN_FRONTEND=noninteractive

ENV LANG=en_US.UTF-8
ENV LANGUAGE=en_US.UTF-8

SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# Install core
RUN apt-get update && apt-get -y upgrade \
    && apt-get install -y openssh-server \
    # Utils
    && apt-get install -y mc btop iotop ncdu tar zip nano vim bash sudo sed wget ca-certificates curl unzip gnupg build-essential git ninja-build gettext cmake fd-find ripgrep gh age byobu software-properties-common bat tmux locales \
    # Python
    && apt-get install -y python3 python3-pip python3-venv \
    # Go
    && apt-get install -y golang-go \
    # .NET
    && apt-get install -y dotnet-sdk-10.0 aspnetcore-runtime-10.0 \
    # Net utils
    && apt-get install -y iputils-ping traceroute telnet dnsutils iperf nmap \
    && apt-get clean \
    && rm -rf /var/lib/apt/lists/*

ENV PATH="/usr/local/go:$PATH"

# Install docker client
RUN install -m 0755 -d /etc/apt/keyrings \
    && curl -fsSL https://download.docker.com/linux/ubuntu/gpg | gpg --dearmor -o /etc/apt/keyrings/docker.gpg \
    && chmod a+r /etc/apt/keyrings/docker.gpg \
    && echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/ubuntu $(. /etc/os-release && echo $VERSION_CODENAME) stable" \
        > /etc/apt/sources.list.d/docker.list \
    && apt-get update \
    && apt-get install -y \
        redis-tools \
        postgresql-client \
        docker-ce-cli \
        docker-compose-plugin \
        docker-buildx-plugin \
    && apt-get clean \
    && rm -rf /var/lib/apt/lists/*

# Install fastfetch
RUN add-apt-repository ppa:zhangsongcui3371/fastfetch \
    && apt-get update && apt-get install -y fastfetch \
    && apt-get clean \
    && rm -rf /var/lib/apt/lists/*

# Install Node.js
RUN curl -fsSL https://deb.nodesource.com/setup_24.x | bash - \
    && apt-get update \
    && apt-get install -y nodejs \
    && apt-get clean \
    && rm -rf /var/lib/apt/lists/*

# Install nvim
RUN curl -LO https://github.com/neovim/neovim/releases/latest/download/nvim-linux-x86_64.tar.gz \
    && rm -rf /opt/nvim-linux-x86_64 \
    && tar -C /opt -xzf nvim-linux-x86_64.tar.gz \
    && rm nvim-linux-x86_64.tar.gz

ENV PATH="/opt/nvim-linux-x86_64/bin:$PATH"

# Config SSH
# Uncomment root login and disallow it, ssh access is given through Tailscale
RUN sed -ri "s|^#PermitRootLogin|PermitRootLogin|" /etc/ssh/sshd_config \
    && sed -i "s|PermitRootLogin without-password|PermitRootLogin yes|" /etc/ssh/sshd_config \
    && sed -i "s|PermitRootLogin prohibit-password|PermitRootLogin yes|" /etc/ssh/sshd_config \
    && sed -ri "s|^#?PermitRootLogin\s+.*|PermitRootLogin no|" /etc/ssh/sshd_config \
    && sed -ri "s|UsePAM yes|#UsePAM yes|g" /etc/ssh/sshd_config

# UTF-8
RUN sed -i 's/^# *en_US.UTF-8 UTF-8/en_US.UTF-8 UTF-8/' /etc/locale.gen \
    && locale-gen

# Cleaning
RUN apt-get clean autoclean -y \
    && apt-get autoremove -y \
    && rm -rf /var/lib/apt/lists/* \
    && rm -rf /var/log/* \
    && rm -rf /tmp/* \
    && rm -rf /var/tmp/* \
    #    && rm -rf /usr/share/doc/ \
    #    && rm -rf /usr/share/man/ \
    && rm -rf $HOME/.cache

# Install Yazi
RUN wget https://github.com/sxyazi/yazi/releases/latest/download/yazi-x86_64-unknown-linux-gnu.zip \
    && unzip yazi-x86_64-unknown-linux-gnu.zip -d yazi-temp \
    && mv yazi-temp/*/yazi yazi-temp/*/ya /usr/local/bin/ \
    && rm -rf yazi-temp yazi-x86_64-unknown-linux-gnu.zip

#Install Zoxide
RUN curl -sSfL https://raw.githubusercontent.com/ajeetdsouza/zoxide/main/install.sh | sh -s - --bin-dir /usr/local/bin/

# Install fzf
RUN curl -L https://github.com/junegunn/fzf/releases/download/0.48.0/fzf-0.48.0-linux_amd64.tar.gz -o /tmp/fzf.tar.gz \
    && tar -xzf /tmp/fzf.tar.gz -C /usr/local/bin \
    && rm /tmp/fzf.tar.gz

# Install oh-my-posh
RUN curl -s https://ohmyposh.dev/install.sh | bash -s -- -d /usr/local/bin

# Install ctop
RUN wget https://github.com/bcicen/ctop/releases/download/v0.7.7/ctop-0.7.7-linux-amd64 -O /usr/local/bin/ctop \
    && chmod +x /usr/local/bin/ctop

ARG WORKSPACE_UID
ARG WORKSPACE_GID
ARG WORKSPACE_USER
ENV WORKSPACE_USER=$WORKSPACE_USER

ARG DOCKER_GID

RUN --mount=type=secret,id=workspace_password,env=WORKSPACE_PASSWORD \
    groupadd -g $WORKSPACE_GID $WORKSPACE_USER \
    && useradd -m -s /bin/bash -u $WORKSPACE_UID -g $WORKSPACE_GID $WORKSPACE_USER \
    && echo "${WORKSPACE_USER}:${WORKSPACE_PASSWORD}" | chpasswd

# Optional, give sudo and docker permissions
RUN if ! getent group "$DOCKER_GID" >/dev/null; then \
        if getent group docker >/dev/null; then \
            groupmod -g "$DOCKER_GID" docker; \
        else \
            groupadd -g "$DOCKER_GID" docker; \
        fi; \
    fi \
    && usermod -aG sudo "$WORKSPACE_USER" \
    && usermod -aG "$DOCKER_GID" "$WORKSPACE_USER"

COPY ./scripts /home/$WORKSPACE_USER
RUN chown -R $WORKSPACE_USER:$WORKSPACE_USER /home/$WORKSPACE_USER

USER $WORKSPACE_USER
WORKDIR /home/$WORKSPACE_USER

# Prepare SSH configuration, and .config folder
RUN mkdir -p /home/$WORKSPACE_USER/.ssh \
    && touch /home/$WORKSPACE_USER/.ssh/known_hosts \
    && mkdir -p /home/$WORKSPACE_USER/.config

# Install pnpm
ENV PNPM_HOME="/home/$WORKSPACE_USER/.local/share/pnpm"
ENV GOPATH="/home/$WORKSPACE_USER/go"

ENV PATH="$PNPM_HOME/bin:$GOPATH/bin:/home/$WORKSPACE_USER/.venv/bin:$PATH"

RUN curl -fsSL https://get.pnpm.io | SHELL=/bin/bash sh - \
    && pnpm config set global-bin-dir "$PNPM_HOME/bin" \
    && pnpm --version

# Install Pi and setup pi; prune unused packages in the same layer.
RUN pnpm add -g --ignore-scripts @earendil-works/pi-coding-agent \
    && git clone https://github.com/kunrex/pikit.git ~/.pi \
    && cd ~/.pi \
    && pnpm install --ignore-scripts \
    && pnpm approve-builds --all \
    && pnpm store prune

# Add PATH to path
RUN echo "export PATH=\$PATH:$PATH:" >> /home/$WORKSPACE_USER/.path

USER root

COPY entry/entrypoint.sh /
RUN chmod +x /entrypoint.sh

EXPOSE 22/tcp
ENTRYPOINT ["/entrypoint.sh"]

CMD ["/usr/sbin/sshd", "-D"]
