# Watchtower is no longer maintained

Its makers closed the project in December 2025, so it gets no more fixes, also not for security.
On Docker 29 and later it is reported to stop with "client version 1.25 is too old".

**Moving to IBRAMENU 3?** Remove Watchtower first. It updates every container at 3 am, and would
update IBRAMENU 3 by itself. IBRAMENU 3 updates your apps for you, when you choose.

To remove Watchtower:

    cd /opt/appdata/watchtower && sudo docker compose down

If you continue, Watchtower is installed and updates all your containers every morning at 3 am.
