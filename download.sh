#!/bin/sh
# Lädt das Linux-Paket in den aktuellen Ordner. Keine Installation, kein
# Dienststart und kein Zugriff auf den Heizungsbus. Aufruf: sh download.sh
set -eu

# Version und SHA-256 der veröffentlichten Prüfsummenliste gehören zusammen.
# So würde auch eine nachträglich ausgetauschte Liste auffallen.
version=v0.1.1
sums_hash=22f82bed5b019990daf66fff2026b06cbb88ef855964f94db778ab316f3327ff
base="https://github.com/mschlappa/heatronic-proxy/releases/download/$version"

# Meldungen auf Deutsch oder Englisch, je nach Sprache des Terminals.
say() {
    case ${LC_ALL:-${LC_MESSAGES:-${LANG:-}}} in
        de*) printf '%s\n' "$1" ;;
        *)   printf '%s\n' "$2" ;;
    esac
}

# uname meldet die Architektur des laufenden Systems. Der erste Pi und
# der erste Pi Zero brauchen die eigene ARMv6-Ausgabe.
if [ "$(uname -s)" != Linux ]; then
    say "Bitte auf dem Linux-Rechner ausführen." "Run this script on Linux." >&2
    exit 1
fi
arch=$(uname -m)
case "$arch" in
    armv6l)         cpu=armv6 ;;
    armv7l|armv8l)  cpu=armv7 ;;
    aarch64|arm64)  cpu=arm64 ;;
    x86_64)         cpu=amd64 ;;
    *) say "Unbekannte Architektur: $arch" "Unsupported architecture: $arch" >&2; exit 1 ;;
esac
file="heatronic-proxy-linux-$cpu.tar.gz"
printf 'Heatronic Proxy %s · Linux %s (%s)\n' "$version" "$cpu" "$arch"

# Auch einen vorhandenen Ordner oder einen defekten Link nicht überschreiben.
for name in heatronic-proxy "$file" SHA256SUMS; do
    if [ -e "$name" ] || [ -L "$name" ]; then
        say "$name existiert bereits. Bitte einen leeren Ordner wählen." \
            "$name already exists. Please use an empty directory." >&2
        exit 1
    fi
done

# Erst in einem eigenen Unterordner arbeiten. Bei Fehlern oder Abbruch
# entfernt die Shell nur den für diesen Download angelegten Ordner.
tmp=$(mktemp -d ./.heatronic-download.XXXXXXXX)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
(
    cd "$tmp"
    say "Lade Paket und Prüfsummen herunter …" "Downloading package and checksums …"
    curl -q -fsSL --proto '=https' -o "$file" "$base/$file"
    curl -q -fsSL --proto '=https' -o SHA256SUMS "$base/SHA256SUMS"

    # Erst die Liste selbst prüfen, dann nur den Eintrag für unser Paket.
    # Bei einer Abweichung stoppt das Skript vor dem Entpacken.
    printf '%s  SHA256SUMS\n' "$sums_hash" | sha256sum -c -
    grep -F "  $file" SHA256SUMS | sha256sum -c -
    tar -xzf "$file"
    test -x heatronic-proxy/heatronic-proxy
)

# Erst nach erfolgreicher Prüfung die fertigen Dateien bereitstellen.
mv -n "$tmp/$file" "$tmp/SHA256SUMS" "$tmp/heatronic-proxy" .
say "Fertig. Die Demo kannst du so starten:" "Ready. To start the demo, run:"
printf '  cd heatronic-proxy\n  ./heatronic-proxy -demo\n'
