#!/bin/bash
######################################################################
# Title   : Install Linkwarden
# By      : Sycotix, DiscDuck, Taos15
# License : General Public License GPL-3.0-or-later
# Another fine product brought to you by IBRACORP™
######################################################################

# Include ibrafunc for all the awesome functions
source /opt/ibracorp/ibramenu/ibrafunc.sh
# source /opt/ibracorp/ibramenu/MenuOptions/Submenu Networking/Dockerproxy/Dockerproxy.sh
# Linkwarden config

# Prints a setting from an existing install
saved_setting() {
    sed -n "s/^$1=//p" /opt/appdata/Linkwarden/.env 2>/dev/null | head -1
}

# A database only starts with the Postgres version that created it, and only
# opens with its own password. Keep both when installing again. Only root can
# look inside the database folder.
postgres_version="$(sudo cat /opt/appdata/Linkwarden/pgdata/PG_VERSION 2>/dev/null)"
postgres_password="$(saved_setting POSTGRES_PASSWORD)"
if [ -z "$postgres_version" ]; then
    postgres_version=16
    # No database yet. Characters such as @ do not work in its address.
    if [[ "$postgres_password" == *[!A-Za-z0-9._~-]* ]]; then
        postgres_password=""
    fi
fi

# Nobody has to type these, so create the ones that are missing
postgres_password="${postgres_password:-$(openssl rand -hex 24)}"
nextauth_secret="$(saved_setting NEXTAUTH_SECRET)"
nextauth_secret="${nextauth_secret:-$(openssl rand -hex 32)}"
if [ -z "$postgres_password" ] || [ -z "$nextauth_secret" ]; then
    echo "Could not create the passwords. Linkwarden was not installed."
    exit 1
fi

# App Info
app="Linkwarden"                             # App Name
title="linkwarden"                           # Readable App Title
image="ghcr.io/linkwarden/linkwarden:latest" # Image and Tag
volumes="    volumes:
      - ./data:/data/data" # Volumes
tp_app=""                  # Theme Park App Name
porte="8099"               # External Port
porti="3000"
extrapayload="    environment:
      - DATABASE_URL=postgresql://postgres:\${POSTGRES_PASSWORD}@linkwarden-db:5432/postgres

    " # Extra Payload to add to the Compose add 4 spance to the top group for example environment: and 6 for the childs (if copy and pasting you just need to add the space to the parent).

# The address people open Linkwarden at. Keep one that was changed by hand.
nextauth_url="$(saved_setting NEXTAUTH_URL)"
if [ -z "$nextauth_url" ] || [ "$nextauth_url" = "http://localhost:3000" ]; then
    nextauth_url="http://$(hostname -I | awk '{print $1}'):$porte/api/v1/auth"
fi

appcreate_local() {
    msgbox "Installing $title..."
    mkdir -p "/opt/appdata/$app" && cd "/opt/appdata/$app"
    rm -f compose.yaml
    # This file holds the passwords, so only root may read it
    touch .env
    chmod 600 .env
    tee <<-EOF >.env
APP_NAME=$app
IMAGE=$image
TP_APP=$tp_app
PORTE=$porte
PORTI=$porti
NEXTAUTH_URL=$nextauth_url
POSTGRES_PASSWORD=$postgres_password
NEXTAUTH_SECRET=$nextauth_secret
EOF
    tee <<-EOF >compose.yaml
services:
  postgres:
    image: postgres:$postgres_version
    env_file: .env
    restart: always
    volumes:
      - ./pgdata:/var/lib/postgresql/data
    networks:
      default:
        aliases:
          - linkwarden-db
$apparmor_compose
  linkwarden:
    image: \${IMAGE:?err}
    depends_on:
      - postgres
    env_file:
      - /opt/appdata/$app/.env
      - /opt/appdata/.id.env
      - /opt/appdata/.timezone.env
EOF
    if [ ! -z "$tp_app" ]; then
        echo "      - /opt/appdata/.themepark.env" >>compose.yaml
    fi
    if [ ! -z "$volumes" ]; then
        echo "$volumes" >>compose.yaml
    fi
    if [ ! -z "$porti" ]; then
        tee <<-EOF >>compose.yaml
    ports:
      - \${PORTE:?err}:\${PORTI:?err}
EOF
    fi

    tee <<-EOF >>compose.yaml
    networks:
      - default
      - $dockernet
    restart: unless-stopped
$apparmor_compose
$extrapayload
networks:
  $dockernet:
    driver: bridge
    external: true
EOF
  docker compose up -d --force-recreate
}

# Execute
appgreetings
appcreate_local
appfinalization
