#!/bin/sh
# Prepares a disposable container to act as a managed host. Runs as root
# inside that container, never on a real machine.
set -eu
umask 022

useradd --system --no-create-home --shell /usr/sbin/nologin ibramenu-agent
install -d -m 755 /usr/local/lib/ibramenu-agent
install -m 755 /poc/ibramenu-agent-0.1.0 /usr/local/lib/ibramenu-agent/ibramenu-agent
ln -s /usr/local/lib/ibramenu-agent/ibramenu-agent /usr/local/bin/ibramenu-agent

# These containers have no systemd. A stand-in records what it is asked, so
# the tests can see the exact command. test-vm.sh uses the real systemd.
cat > /usr/bin/systemctl <<'STUB'
#!/bin/sh
echo "$*" >> /var/log/systemctl.log
STUB
chmod 755 /usr/bin/systemctl
: > /var/log/systemctl.log

# A package source on the local disk: version 1.0 of a demo package is
# installed, and version 2.0 is on offer. No network is needed.
mkdir -p /opt/repo
for v in 1.0 2.0; do
	d=/tmp/pkg-$v
	mkdir -p "$d/DEBIAN"
	printf 'Package: ibramenu-demo\nVersion: %s\nArchitecture: all\nMaintainer: Proof of concept <poc@example.invalid>\nDescription: demo package\n' "$v" > "$d/DEBIAN/control"
	dpkg-deb --build "$d" "/tmp/ibramenu-demo_${v}_all.deb" >/dev/null
done
dpkg -i /tmp/ibramenu-demo_1.0_all.deb >/dev/null
cp /tmp/ibramenu-demo_2.0_all.deb /opt/repo/
{
	dpkg-deb -f /opt/repo/ibramenu-demo_2.0_all.deb
	echo "Filename: ./ibramenu-demo_2.0_all.deb"
	echo "Size: $(stat -c %s /opt/repo/ibramenu-demo_2.0_all.deb)"
	echo "SHA256: $(sha256sum /opt/repo/ibramenu-demo_2.0_all.deb | cut -d' ' -f1)"
	echo
} > /opt/repo/Packages
rm -rf /etc/apt/sources.list /etc/apt/sources.list.d/*
echo 'deb [trusted=yes] file:/opt/repo ./' > /etc/apt/sources.list
apt-get update >/dev/null 2>&1
