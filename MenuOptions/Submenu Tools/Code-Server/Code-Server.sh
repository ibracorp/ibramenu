#!/bin/bash
######################################################################
# Title   : Install Code-Server
# By      : Sycotix, DiscDuck, Taos15
# License : General Public License GPL-3.0-or-later
# Another fine product brought to you by IBRACORP™
######################################################################

# Include ibrafunc for all the awesome functions
source /opt/ibracorp/ibramenu/ibrafunc.sh

# Code Server can edit files as root, so it must never start without a password.
# Keep the password of an existing install, otherwise create one.
compose_file="/opt/appdata/code-server/compose.yaml"
password=$(sed -n 's/^ *- PASSWORD=//p' "$compose_file" 2>/dev/null | head -1)
if [ -z "$password" ]; then
  password=$(openssl rand -hex 16)
fi
if [ -z "$password" ]; then
  echo "Could not create a password. Code Server was not installed."
  exit 1
fi

# The password is saved in the compose file, so only root may read it.
umask 077
if [ -f "$compose_file" ]; then
  chmod 600 "$compose_file"
fi

# App Info
app="code-server"                               # App Name
title="Code Server"                             # Readable App Title
image="lscr.io/linuxserver/code-server:latest"  # Image and Tag
volumes="    volumes:
      - /opt/appdata/\${APP_NAME:?err}:/config
      - /opt:/opt"                              # Volumes
tp_app=""                                       # Theme Park App Name
porte="8443"                                    # External Port
porti="8443"                                    # Internal Port
extrapayload="    environment:
      - PUID=0
      - PGID=0
      - PASSWORD=$password"                     # Extra Payload to add to the Compose

# Execute
app
echo
echo "Password: $password"
echo "It is saved in $compose_file"
