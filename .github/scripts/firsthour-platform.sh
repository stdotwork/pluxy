set -eu -o pipefail
sudo apt-get update -q >/dev/null
sudo apt-get install -qy --no-install-recommends qemu-system-x86 linux-image-virtual initramfs-tools >/dev/null
kernel=$(ls /boot/vmlinuz-*-generic | sort -V | tail -1)
version=${kernel#/boot/vmlinuz-}
sudo mkinitramfs -o /tmp/initramfs "$version"
boot_guest() (
set -eu -o pipefail
echo "Trying $1"
trap 'if mountpoint -q /guest; then sudo umount /guest; fi; docker rm -f guest || true; sudo rm -f /tmp/drive' EXIT
case "$1" in
  fedora*) packages="dnf install -y systemd shadow-utils tar gzip openssl python3 jq dbus-daemon" ;;
  arch*) packages="pacman -Syu --noconfirm systemd dbus python jq curl tar openssl" ;;
  *) packages="apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y systemd-sysv dbus-user-session curl openssl python3 jq" ;;
esac
docker run --name guest "$1" bash -ec "$packages && useradd -m -s /bin/bash tester" > /tmp/pkg.log || { tail -20 /tmp/pkg.log; exit 1; }
truncate -s 5G /tmp/drive
mkfs.ext4 -q /tmp/drive
sudo mkdir -p /guest
sudo mount -o loop /tmp/drive /guest
docker export guest | sudo tar -xf - -C /guest
sudo rm -f /guest/etc/machine-id
sudo cp -r trial /guest/trial
sudo chmod -R a+rX /guest/trial
sudo mkdir -p /guest/var/lib/systemd/linger /guest/etc/systemd/system/multi-user.target.wants
sudo touch /guest/var/lib/systemd/linger/tester
sudo tee /guest/etc/systemd/system/trial.service >/dev/null <<'UNIT'
[Unit]
After=systemd-logind.service network.target
[Service]
Type=oneshot
ExecStart=/bin/bash /trial/start
StandardOutput=tty
StandardError=tty
TTYPath=/dev/ttyS0
UNIT
sudo ln -s ../trial.service /guest/etc/systemd/system/multi-user.target.wants/trial.service
sudo tee /guest/trial/start >/dev/null <<'START'
set -eu
trap 'systemctl poweroff --no-block' EXIT
cat /etc/os-release | head
grep MemTotal /proc/meminfo
cat /proc/sys/kernel/random/boot_id
uid=$(id -u tester)
systemctl start user@"$uid".service
python3 /trial/fake-upstream.py /tmp 39001 &
fake=$!
runuser -u tester -- env XDG_RUNTIME_DIR="/run/user/$uid" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$uid/bus" bash /trial/check
kill "$fake"
START
sudo tee /guest/trial/check >/dev/null <<'CHECK'
set -eu -o pipefail
cd "$HOME"
export PATH="$HOME/.local/bin:$PATH"
if ! test -e done; then
  curl -fsSL file:///trial/install.sh | sh -s -- --version 0.0.1 --base-url file:///trial --no-service
  pluxy init -port 0 > /dev/null
  pluxy service install
fi
for i in {1..40}; do pluxy status >/dev/null 2>&1 && break; sleep .5; done
pluxy service status
if ! test -e done; then
  pluxy setup apply --pick pluxy/openai-compatible
  openssl rand -hex 20 | pluxy account add pluxy/openai-compatible --input base_url=http://127.0.0.1:39001/v1
fi
pluxy model list
cfg=$(find "$HOME" -path '*/pluxy/config.json' | head -1)
addr=$(jq -er .listen "$cfg")
key=$(jq -er '.client_keys[0]' "$cfg")
curl -fsS -H "Authorization: Bearer $key" -H 'Content-Type: application/json' "http://$addr/v1/chat/completions" -d '{"model":"fake-gpt","messages":[{"role":"user","content":"hi"}]}' | jq -e '.choices[0].message.content | startswith("ok from")'
pluxy usage events
if test -e done; then
  pluxy uninstall --yes
  test ! -f "$cfg"
  test ! -L "$HOME/.local/bin/pluxy"
  echo "Cold boot and uninstall passed"
else
  touch done
  echo "First answer after ${SECONDS}s"
fi
CHECK
sudo umount /guest
for attempt in 1 2; do
  sudo timeout 210 qemu-system-x86_64 -enable-kvm -cpu host -smp 2 -m 2048 -no-reboot -display none -serial stdio -nic none -vga none -kernel "$kernel" -initrd /tmp/initramfs -drive file=/tmp/drive,if=virtio,format=raw -append "root=/dev/vda rw console=ttyS0 quiet systemd.show_status=error systemd.unit=multi-user.target panic=5" | tee "/tmp/boot$attempt"
  if [[ $attempt == 1 ]]; then grep 'First answer after' /tmp/boot1; else grep 'Cold boot and uninstall passed' /tmp/boot2; fi
done
 )
errors=0
for distro in archlinux:latest debian:stable fedora:latest; do
  set +e
  boot_guest "$distro"
  rc=$?
  set -e
  echo "$distro exited with $rc"
  if [[ $rc != 0 ]]; then errors=1; fi
done
exit "$errors"
