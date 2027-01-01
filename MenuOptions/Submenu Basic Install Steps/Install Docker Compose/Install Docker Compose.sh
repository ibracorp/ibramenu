#!/bin/bash

######################################################################
# Title   : Install Docker Compose
# By      : Sycotix, ibros
# License : General Public License GPL-3.0-or-later
# Another fine product brought to you by IBRACORP™
######################################################################

# Include ibrafunc for all the awesome functions
source /opt/ibracorp/ibramenu/ibrafunc.sh

# Docker Compose comes from Docker's own packages, like Docker itself, so it is
# kept up to date together with the system.
install_docker_compose () {
  if ! packaged_compose; then
    sudo apt-get update
    if ! sudo apt-get install docker-compose-plugin -y; then
      echo
      echo "Couldn't install Docker Compose from Docker's packages. Nothing was changed."
      echo "Run \"Install Docker\" first, then this step again."
      exit 1
    fi
  fi
  # What this step downloaded up to version 2.5 would still be used first
  remove_old_compose
  docker compose version
}

install_docker_compose
