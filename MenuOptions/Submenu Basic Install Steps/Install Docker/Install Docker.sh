#!/bin/bash

######################################################################
# Title   : Install Docker
# By      : Sycotix, DiscDuck, Taos15
# License : General Public License GPL-3.0-or-later
# Another fine product brought to you by IBRACORP™
######################################################################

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

install_docker () {
  read -r docker_distro docker_release <<<"$(docker_packages_for)"
  if [ -z "$docker_release" ]; then
    echo "Docker has no packages for this system. Install Docker yourself instead."
    exit 1
  fi

  sudo apt-get remove docker docker-engine docker.io containerd runc
  # An entry left by an earlier failed attempt would make apt-get update fail
  sudo rm -f /etc/apt/sources.list.d/docker.list /etc/apt/sources.list.d/docker.sources
  sudo apt-get update
  sudo apt-get install ca-certificates curl lsb-release -y
  sudo mkdir -p /etc/apt/keyrings
  sudo curl -fsSL "https://download.docker.com/linux/$docker_distro/gpg" -o /etc/apt/keyrings/docker.asc
  sudo chmod a+r /etc/apt/keyrings/docker.asc
  sudo tee /etc/apt/sources.list.d/docker.sources >/dev/null <<EOF
Types: deb
URIs: https://download.docker.com/linux/$docker_distro
Suites: $docker_release
Components: stable
Architectures: $(dpkg --print-architecture)
Signed-By: /etc/apt/keyrings/docker.asc
EOF
  sudo apt-get update
  sudo apt-get install docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin -y
  sudo groupadd docker
  sudo usermod -aG docker $USER 
}

create_docker_network () {
  read -p "Choose the name for your custom docker network (ex. ibranet) : " customnetwork
  customnetwork=${customnetwork:-ibranet}
  sed -i "s/^dockernet=.*$/dockernet=$customnetwork/" /opt/ibracorp/ibramenu/.profile

  docker network create "$customnetwork" > /dev/null 2>&1
}

install_docker
create_docker_network
