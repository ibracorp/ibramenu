#!/bin/bash
######################################################################
# Title   : IBRAMENU Supporter Menu
# By      : Sycotix, DiscDuck
# License : General Public License GPL-3.0-or-later
# Another fine product brought to you by IBRACORP™
######################################################################

# Include ibrafunc for all the awesome functions
source /opt/ibracorp/ibramenu/ibrafunc.sh

# Define
tokenfile="/opt/ibracorp/token"
token=""
check_token="invalid"
check_access="invalid"

# Check for local token file
check_token() {
  if [ -f $tokenfile ]; then
    check_token="valid"
  fi
}

# Check if token grants access
check_access() {
  token=$(cat $tokenfile)
  # Pass the token as input, because every user can see a command's arguments
  access=$(curl -K - -s https://raw.githubusercontent.com/ibracorp/ibramenu-supporter/main/ACCESS <<<"user = \"ibracorp:$token\"")
  if [ "$access" = "validated" ]; then
    check_access="valid"
  fi
}

# Explain that nobody needs to buy a token any more
explain_supporter_menu() {
  ibralogo
  msgbox "Supporter Menu"
  tee <<-EOF
IBRAMENU is becoming completely free for everyone, so please do not
buy a Supporter token.

Already a supporter? Nothing changes for you, and your token still
works here. Thank you for helping this project get this far.
EOF
  if [ "$check_token" = "valid" ]; then
    echo
    echo "The token saved on this system was not accepted. Check your internet"
    echo "connection, or enter the token again."
  fi
}

# Request token and store local
request_local_token() {
  read -r -p "Enter your existing Supporter token, or press Enter to go back: " token
  if [ -n "$token" ]; then
    private_file "$tokenfile"
    echo "$token" >"$tokenfile"
    echo "Token saved. Open the Supporter Menu again to use it."
  fi
}

check() {
  check_token
  if [ $check_token = "valid" ]; then
    check_access
  fi
}

# Execute
check
if [ "$check_token" = "valid" ] && [ "$check_access" = "valid" ]; then
  ibramenusupporter="/opt/ibracorp/ibramenu-supporter"
  if [ -d "$ibramenusupporter" ]; then
    rm -r "$ibramenusupporter"
  fi
  # Git asks for the token through this helper, so it is not shown to other users
  # in the list of running commands, and not saved in the downloaded copy.
  SUPPORTER_TOKEN="$token" git \
    -c credential.helper= \
    -c credential.helper='!f() { echo username=oauth2; echo "password=$SUPPORTER_TOKEN"; }; f' \
    clone -b main --single-branch https://github.com/ibracorp/ibramenu-supporter.git "$ibramenusupporter"
  find "$ibramenusupporter" -type f -iname "*.sh" -exec chmod +x {} \;
  /opt/ibracorp/ibramenu/ibramenu.sh "$ibramenusupporter/MenuOptions/"
else
  explain_supporter_menu
  echo
  request_local_token
fi
