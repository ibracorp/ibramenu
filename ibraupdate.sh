#!/bin/bash
set -euo pipefail

######################################################################
# Title   : IBRAUPDATE - Updater for IBRAMENU
# By      : Sycotix, DiscDuck, Taos15
# License : General Public License GPL-3.0-or-later
# Another fine product brought to you by IBRACORP™
######################################################################

# Update configuration (overridable for testing)
ifolder="${IBRAMENU_INSTALL_ROOT:-/opt/ibracorp/ibramenu}"
clone_source="${IBRAMENU_CLONE_SOURCE:-https://github.com/ibracorp/ibramenu.git}"
clone_branch="${IBRAMENU_CLONE_BRANCH:-main}"
skip_packages="${IBRAMENU_SKIP_PACKAGES:-0}"

# Docker's rule for the name of a network
valid_network() {
  [[ "$1" =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]]
}

# Everything is inside one function, so the whole script is read before the
# folder it is in is replaced.
update_ibramenu() {
  local new="$ifolder.new" old="$ifolder.old" network=""

  if [ "$(id -u)" -ne 0 ] && [ ! -w "$(dirname "$ifolder")" ]; then
    exec sudo "$0" "$@"
  fi
  mkdir -p "$(dirname "$ifolder")"
  if [ "$skip_packages" -ne 1 ] && ! command -v mdless >/dev/null 2>&1; then
    apt update
    apt install -y ruby ruby-dev build-essential
    gem install mdless --no-document
  fi

  # Download first. The menu that works stays in place until the new one is complete.
  echo "Downloading the newest IBRAMENU..."
  rm -rf "$new"
  if ! git clone -q -b "$clone_branch" --single-branch "$clone_source" "$new" ||
    [ ! -f "$new/ibramenu.sh" ] || [ ! -f "$new/.profile" ]; then
    rm -rf "$new"
    echo
    echo "Couldn't download the new version, so nothing was changed. Your menu still works."
    echo "Check the internet connection of this server, then run 'ibraupdate' again."
    exit 1
  fi
  find "$new" -type f -iname "*.sh" -exec chmod +x {} \;

  # Keep the Docker network that the apps use. Ask only when none is saved.
  if [ -f "$ifolder/.profile" ]; then
    network="$(sed -n 's/^dockernet=//p' "$ifolder/.profile" | head -n 1)"
  fi
  if ! valid_network "$network"; then
    read -r -p "Enter the name of your custom Docker network, or press Enter for ibranet: " network || true
    if ! valid_network "$network"; then
      network="ibranet"
    fi
  fi
  sed -i "s/^dockernet=.*$/dockernet=$network/" "$new/.profile"

  # Swap the folders
  rm -rf "$old"
  if [ -d "$ifolder" ]; then
    mv "$ifolder" "$old"
  fi
  if ! mv "$new" "$ifolder"; then
    if [ -d "$old" ]; then
      mv "$old" "$ifolder"
    fi
    rm -rf "$new"
    echo "Couldn't put the new version in place, so nothing was changed. Your menu still works."
    exit 1
  fi
  rm -rf "$old"

  docker network create "$network" >/dev/null 2>&1 || true
  echo "IBRAMENU is now version $(cat "$ifolder/version"). Your apps keep using the Docker network $network."
  echo "Type 'ibramenu' to open it."
}

update_ibramenu "$@"
exit 0
