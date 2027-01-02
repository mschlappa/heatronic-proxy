#!/bin/sh
# Lädt das Linux- oder macOS-Paket in den aktuellen Ordner. Keine Installation, kein
# Dienststart und kein Zugriff auf den Heizungsbus. Aufruf: sh download.sh
set -eu

# Version und SHA-256 der veröffentlichten Prüfsummenliste gehören zusammen.
# So würde auch eine nachträglich ausgetauschte Liste auffallen.
version=v0.3.0
sums_hash=6322e79b450f2b8af7b1a22e9037e24154106bd4296af497a84029586d49255b
base="https://github.com/mschlappa/heatronic-proxy/releases/download/$version"

# Meldungen auf Deutsch oder Englisch, je nach Sprache des Terminals.
say() {
    case ${LC_ALL:-${LC_MESSAGES:-${LANG:-}}} in
        de*) printf '%s\n' "$1" ;;
        *)   printf '%s\n' "$2" ;;
    esac
}

# Ein Mac und ein Pi können beide ARM64 melden. Für das passende Paket
# brauchen wir deshalb auch das Betriebssystem.
system=$(uname -s)
arch=$(uname -m)
case "$system:$arch" in
    Linux:armv6l)              target=linux-armv6 ;;
    Linux:armv7l|Linux:armv8l) target=linux-armv7 ;;
    Linux:aarch64|Linux:arm64) target=linux-arm64 ;;
    Linux:x86_64)              target=linux-amd64 ;;
    Darwin:arm64)              target=macos-arm64 ;;
    Darwin:x86_64)             target=macos-amd64 ;;
    *) say "Kein Paket für $system ($arch)." "No package for $system ($arch)." >&2; exit 1 ;;
esac
file="heatronic-proxy-$target.tar.gz"
printf 'Heatronic Proxy %s · %s\n' "$version" "$target"
if [ "$system" = Darwin ]; then
    say "Auf dem Mac laufen Demo und Empfangstest. Die Pitiny braucht Linux." \
        "The Mac runs the demo and receiver check. The Pitiny requires Linux."
fi

# Beide Werkzeuge lesen dieselbe Prüfsummenliste von der Standardeingabe.
verify() {
    if [ "$system" = Darwin ]; then
        shasum -a 256 -c -
    else
        sha256sum -c -
    fi
}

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
    printf '%s  SHA256SUMS\n' "$sums_hash" | verify
    grep -F "  $file" SHA256SUMS | verify
    tar -xzf "$file"
    test -x heatronic-proxy/heatronic-proxy
)

# Erst nach erfolgreicher Prüfung die fertigen Dateien bereitstellen.
mv -n "$tmp/$file" "$tmp/SHA256SUMS" "$tmp/heatronic-proxy" .
say "Fertig. Die Demo kannst du so starten:" "Ready. To start the demo, run:"
printf '  cd heatronic-proxy\n  ./heatronic-proxy -demo\n'
