#!/bin/bash
set -euo pipefail

######################################################################
# Title   : IBRAINSTALL Installer and Updater for IBRAMENU
# By      : Sycotix, DiscDuck, Taos15
# License : General Public License GPL-3.0-or-later
# Another fine product brought to you by IBRACORP™
######################################################################

# Install configuration (overridable for testing)
prefix_dir="${IBRAMENU_PREFIX:-/opt/ibracorp}"
ifolder="${IBRAMENU_INSTALL_ROOT:-${prefix_dir}/ibramenu}"
clone_source="${IBRAMENU_CLONE_SOURCE:-https://github.com/ibracorp/ibramenu.git}"
clone_branch="${IBRAMENU_CLONE_BRANCH:-main}"
skip_packages="${IBRAMENU_SKIP_PACKAGES:-0}"
skip_aliases="${IBRAMENU_SKIP_ALIASES:-0}"
skip_motd="${IBRAMENU_SKIP_MOTD:-0}"
profile_alias_file="/etc/profile.d/ibramenu.sh"
launcher_dir="${IBRAMENU_LAUNCHER_DIR:-/usr/local/bin}"

# Docker has separate packages for Ubuntu and Debian. Prints which ones this
# system needs, for example "debian trixie". Mint and similar systems use the
# packages of the Ubuntu or Debian release they are based on.
docker_packages_for() {
  (
    . /etc/os-release
    case " ${ID:-} ${ID_LIKE:-} " in
      *" ubuntu "*) echo "ubuntu ${UBUNTU_CODENAME:-${VERSION_CODENAME:-}}" ;;
      *" debian "*) echo "debian ${DEBIAN_CODENAME:-${VERSION_CODENAME:-}}" ;;
    esac
  )
}

# Check this before changing anything
install_docker=0
if [ "$skip_packages" -ne 1 ] && ! command -v docker >/dev/null 2>&1; then
  install_docker=1
  read -r docker_distro docker_release <<<"$(docker_packages_for)"
  if [ -z "$docker_release" ]; then
    echo "Docker has no packages for this system. Install Docker yourself, then run this again."
    exit 1
  fi
fi

mkdir -p "$(dirname "$ifolder")"

# Clone ibramenu
if [ "$skip_packages" -ne 1 ]; then
  if [ "$install_docker" -eq 1 ]; then
    # An entry left by an earlier failed attempt would make apt update fail
    rm -f /etc/apt/sources.list.d/docker.list /etc/apt/sources.list.d/docker.sources
  fi
  apt update
  apt install sudo curl git ruby ruby-dev build-essential -y
  gem install mdless --no-document

  # Install Docker if not already present
  if [ "$install_docker" -eq 1 ]; then
    apt-get install ca-certificates curl lsb-release -y
    mkdir -p /etc/apt/keyrings
    curl -fsSL "https://download.docker.com/linux/$docker_distro/gpg" -o /etc/apt/keyrings/docker.asc
    chmod a+r /etc/apt/keyrings/docker.asc
    cat >/etc/apt/sources.list.d/docker.sources <<EOF
Types: deb
URIs: https://download.docker.com/linux/$docker_distro
Suites: $docker_release
Components: stable
Architectures: $(dpkg --print-architecture)
Signed-By: /etc/apt/keyrings/docker.asc
EOF
    apt-get update
    apt-get install docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin -y
    groupadd docker 2>/dev/null || true
    usermod -aG docker "${SUDO_USER:-$USER}"
  fi
fi
# Download first. A menu that is already installed stays in place until the
# new one is complete, and keeps the Docker network that its apps use.
rm -rf "$ifolder.new"
if ! git clone -b "$clone_branch" --single-branch "$clone_source" "$ifolder.new"; then
  rm -rf "$ifolder.new"
  echo
  echo "Couldn't download IBRAMENU. Check the internet connection of this server, then run the installer again."
  if [ -d "$ifolder" ]; then
    echo "The menu that was already installed was not changed."
  fi
  exit 1
fi
if [ -f "$ifolder/.profile" ]; then
  saved_network="$(sed -n 's/^dockernet=//p' "$ifolder/.profile" | head -n 1)"
  if [[ "$saved_network" =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]]; then
    sed -i "s/^dockernet=.*$/dockernet=$saved_network/" "$ifolder.new/.profile"
  fi
fi
rm -rf "$ifolder"
mv "$ifolder.new" "$ifolder"
find "$ifolder" -type f -iname "*.sh" -exec chmod +x {} \;

# Install launchers into a directory on PATH
install_launcher() {
  local launcher_name="$1"
  local target_script="$2"

  mkdir -p "$launcher_dir"
  cat <<EOF | tee "${launcher_dir}/${launcher_name}" > /dev/null
#!/bin/bash
exec sudo "${target_script}" "\$@"
EOF
  chmod +x "${launcher_dir}/${launcher_name}"
}

install_launcher "ibramenu" "${ifolder}/ibramenu.sh"
install_launcher "ibraupdate" "${ifolder}/ibraupdate.sh"
install_launcher "ibrauninstall" "${ifolder}/ibrauninstall.sh"

# Add ibramenu as systemwide alias
if [ "$skip_aliases" -ne 1 ]; then
  sudo tee "$profile_alias_file" > /dev/null <<EOF
# IBRAMENU aliases loaded by /etc/profile for login shells.
alias ibramenu='sudo ${ifolder}/ibramenu.sh'
alias ibraupdate='sudo ${ifolder}/ibraupdate.sh'
alias ibrauninstall='sudo ${ifolder}/ibrauninstall.sh'
EOF
  sudo chmod 0644 "$profile_alias_file"
fi

# Include ibrafunc for all the awesome functions
if [ "$skip_motd" -ne 1 ]; then
  source "${ifolder}/ibrafunc.sh"
  ibramotd
  ibralogo
fi
if [[ -n ${1-} ]]
then
  if [ "$1" = all ]
  then
    cd "/opt/ibracorp/ibramenu/MenuOptions/Submenu Basic Install Steps/All Steps in One"
    "./All Steps in One.sh"
    reboot
  else
    msgbox "Type 'ibramenu' to launch IBRAMENU"
    msgbox "Type 'ibraupdate' to update"
    msgbox "Type 'ibrauninstall' to uninstall"
    msgbox "Please reboot after the first installation"
  fi
fi
