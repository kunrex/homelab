#!/bin/bash
echo "start entrypoint.sh"

set -e

: "${WORKSPACE_USER:?WORKSPACE_USER is required}"

# Folder for sshd. No Change.
mkdir -p /var/run/sshd

# Persistent volumes are mounted at stable paths; link them into the workspace user's home.
mkdir -p /mnt/persistent/ssh /mnt/persistent/config /mnt/persistent/gpg /mnt/persistent/workspace
mkdir -p "/home/$WORKSPACE_USER/development"

chown -R "$WORKSPACE_USER:$WORKSPACE_USER" /mnt/persistent/ssh /mnt/persistent/config /mnt/persistent/gpg /mnt/persistent/workspace
chown "$WORKSPACE_USER:$WORKSPACE_USER" "/home/$WORKSPACE_USER" "/home/$WORKSPACE_USER/development"
chmod 700 /mnt/persistent/ssh /mnt/persistent/gpg

touch /mnt/persistent/ssh/known_hosts
chown "$WORKSPACE_USER:$WORKSPACE_USER" /mnt/persistent/ssh/known_hosts

rm -rf "/home/$WORKSPACE_USER/.ssh" "/home/$WORKSPACE_USER/.config" "/home/$WORKSPACE_USER/.gnupg" "/home/$WORKSPACE_USER/development/active"
ln -s /mnt/persistent/ssh "/home/$WORKSPACE_USER/.ssh"
ln -s /mnt/persistent/config "/home/$WORKSPACE_USER/.config"
ln -s /mnt/persistent/gpg "/home/$WORKSPACE_USER/.gnupg"
ln -s /mnt/persistent/workspace "/home/$WORKSPACE_USER/development/active"

# Git configuration is available only after the persistent config volume is linked.
if [ -f "/home/$WORKSPACE_USER/.config/.gitconfig" ]; then
    ln -sfn "/home/$WORKSPACE_USER/.config/.gitconfig" "/home/$WORKSPACE_USER/.gitconfig"
    chown -h "$WORKSPACE_USER:$WORKSPACE_USER" "/home/$WORKSPACE_USER/.gitconfig"
fi

# Clone the latest Pikit configuration on first startup, preserving later edits.
sudo -H -u "$WORKSPACE_USER" env PATH="$PATH" PNPM_HOME="$PNPM_HOME" bash -c '
    set -e
    if [ ! -d "$HOME/.pi" ]; then
        git clone https://github.com/kunrex/pikit.git "$HOME/.pi"
    fi
    cd "$HOME/.pi"
    pnpm install --ignore-scripts
    pnpm approve-builds --all
    pnpm store prune
'

exec "$@"
