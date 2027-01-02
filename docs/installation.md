# Heatronic Proxy auf Linux und macOS

[Zur Übersicht](../README.md) · [English](installation.en.md)

## Download

Auf dem **Mac** kannst du die [Demo](../README.md#erste-schritte-ohne-heizung) und den lokalen Empfangstest ausprobieren. Für den Anschluss der Pitiny brauchst du **Linux**, etwa auf einem Raspberry Pi.

Öffne ein Terminal in einem **leeren Ordner** auf dem Rechner, auf dem du das Programm starten willst. Du brauchst `curl`, `tar` und für die Prüfung `shasum` (macOS) oder `sha256sum` (Linux). Kopiere beide Zeilen zusammen ins Terminal. Der erste Befehl lädt das [kommentierte Skript](https://github.com/mschlappa/heatronic-proxy/blob/main/download.sh). Der zweite führt es nur bei erfolgreichem Download aus.

```sh
curl -fsSLO https://raw.githubusercontent.com/mschlappa/heatronic-proxy/main/download.sh &&
sh download.sh
```

Das Skript wählt das Paket für deinen Rechner, prüft die Liste `SHA256SUMS` und das Archiv und entpackt es in `heatronic-proxy`. Es benötigt kein `sudo`, installiert keinen Dienst und startet kein Programm am Heizungsbus. Archiv und Prüfsummenliste bleiben für dich im Downloadordner.

Nach zwei `OK`-Meldungen und der Erfolgsmeldung kannst du die Version prüfen.

```sh
cd heatronic-proxy
./heatronic-proxy -version
```

Falls eine Zieldatei oder der Ordner `heatronic-proxy` bereits existiert, bricht das Skript ab. Nutze dann einen neuen leeren Ordner. Bei einem Prüfsummenfehler verwende das Paket nicht.

### Manueller Download

Du kannst auch [das passende Paket und SHA256SUMS](https://github.com/mschlappa/heatronic-proxy/releases/tag/v0.3.2) selbst herunterladen. Wähle die Zeile für dein Betriebssystem und die Ausgabe von `uname -m`.

| Ausgabe von `uname -m` | Paket | Typischer Einsatz |
| --- | --- | --- |
| `armv6l` | `linux-armv6` | Pi 1, erster Pi Zero |
| `armv7l` oder `armv8l` | `linux-armv7` | Pi 2 und neuere Modelle mit 32-Bit-Kernel |
| `aarch64` | `linux-arm64` | Pi mit 64-Bit-Kernel |
| `x86_64` | `linux-amd64` | Linux-PC, etwa zum Ausprobieren |
| `arm64` | `macos-arm64` | Mac mit Apple Silicon |
| `x86_64` | `macos-amd64` | Mac mit Intel-Prozessor |

Speichere beide Dateien im selben leeren Ordner. Prüfe das Paket und entpacke es nur nach einem `OK`. Die Mac-Pakete sind nicht von Apple notarisiert.

**macOS** – Für einen Intel-Mac ersetze `arm64` durch `amd64`.

```sh
file=heatronic-proxy-macos-arm64.tar.gz
grep -F "  $file" SHA256SUMS | shasum -a 256 -c - &&
tar -xzf "$file" &&
cd heatronic-proxy
```

**Linux** – Im Beispiel steht `armv6` für den ersten Pi. Ersetze es bei Bedarf durch `armv7`, `arm64` oder `amd64`.

```sh
file=heatronic-proxy-linux-armv6.tar.gz
grep -F "  $file" SHA256SUMS | sha256sum -c - &&
tar -xzf "$file" &&
cd heatronic-proxy
```

Weiter zur [Demo auf macOS und Linux](../README.md#erste-schritte-ohne-heizung). Die folgenden Abschnitte gelten für den Betrieb mit einer Pitiny unter Linux.

## Anschluss prüfen

Die folgenden Schritte setzen eine fachgerecht angeschlossene [Pitiny mit passender Firmware](https://github.com/norberts1/hometop_ht_transceiver) voraus. Für die Demo ist keine Verbindung zur Heizung erforderlich. Diese Anleitung beschreibt nur die Software.

1. Beende die Demo. Stelle sicher, dass kein anderer Dienst wie `ht_proxy.py` den Anschluss nutzt.
2. Der serielle Anschluss des Pi (UART) muss aktiviert und die Linux-Anmeldekonsole darauf deaktiviert sein. Siehe die [Anleitung von Raspberry Pi](https://www.raspberrypi.com/documentation/computers/configuration.html#disable-the-linux-serial-console).
3. Prüfe, welches Gerät zu deiner Platine gehört. `readlink -f /dev/serial0` kann einen Hinweis geben. Auf dem Pi 5 kann der Link auf den Debug-Anschluss zeigen. Prüfe die Zuordnung zu den benutzten Pins, bevor du den Proxy startest.

Bei einer Pitiny an `/dev/ttyAMA0` startest du so.

```sh
./heatronic-proxy -device /dev/ttyAMA0
```

In einem zweiten Terminal im gleichen Ordner prüfst du mit `./heatronic-proxy -check` den Empfang. `RX OK` bedeutet, dass Bytes ankommen. Ob die Heizungsdaten inhaltlich passen, muss dein Auswerteprogramm prüfen. Zum Beenden im ersten Terminal `Strg+C` drücken.

## Dauerbetrieb mit systemd

Diese Schritte passen für Raspberry Pi OS mit der Gerätegruppe `dialout`. Prüfe mit `ls -l /dev/ttyAMA0` die Gruppe. Falls dein Gerät anders heißt, passe `-device` in [der Dienstdatei](../deploy/heatronic-proxy.service) vor dem Installieren an. Beende den manuell gestarteten Proxy. Die erste Zeile legt einmalig ein eigenes Dienstkonto an.

```sh
sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin heatronic-proxy
sudo install -m 0755 heatronic-proxy /usr/local/bin/heatronic-proxy
sudo install -m 0644 deploy/heatronic-proxy.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now heatronic-proxy
sudo systemctl status heatronic-proxy --no-pager
/usr/local/bin/heatronic-proxy -check
```

Für die letzten Meldungen genügt `sudo journalctl -u heatronic-proxy -n 25 --no-pager`. Das Betriebssystem verwaltet die Protokolle.

Beim Start zeigt der Proxy die Version, den seriellen Anschluss und die Adressen für Empfang (`RX`, Port 8088) und Steuerung (`Control`, Port 8089). Bei reinem Empfang steht dort `Control disabled`. `Control LAN client` nennt den zugelassenen Rechner. `FW100 WW-Sofort enabled=true` bedeutet, dass die Funktion freigegeben ist. Es wird dabei kein Warmwasser angefordert. Entferne vor dem Veröffentlichen von Protokollen die privaten IP-Adressen.

## Heimnetz

Ohne `-listen` bleibt der Empfang auf dem Pi. Um zusätzlich auf einer privaten IPv4-Adresse des Pi zu lauschen, ergänze im Startbefehl `-listen` mit dieser Adresse. `hostname -I` zeigt mögliche Adressen an. Wähle die Adresse des Pi im vertrauenswürdigen LAN. Für systemd kannst du `sudo systemctl edit heatronic-proxy` verwenden. Ersetze den Platzhalter und prüfe den Gerätenamen.

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/heatronic-proxy -device /dev/ttyAMA0 -listen <LAN-IP-des-Pi>
```

Nach dem Speichern `sudo systemctl restart heatronic-proxy` ausführen. Der Neustart unterbricht verbundene Leser. Auf einem anderen Rechner mit Python 3 zeigt `python3 examples/read.py <LAN-IP-des-Pi>` nach Ersetzen des Platzhalters fünf Empfangsblöcke an.

Jeder Rechner mit Zugriff auf TCP 8088 kann die Daten lesen. Beschränke die Reichweite per Firewall auf die gewünschten Empfänger. Richte keine Portweiterleitung aus dem Internet ein. Der Steuerport bleibt ohne [ausdrückliche Freigabe](wws.md) geschlossen.

## Wenn etwas nicht funktioniert

| Beobachtung | Prüfen |
| --- | --- |
| `Permission denied` | Gehört das ausführende Konto zur Gerätegruppe? `id` und `ls -l` prüfen. |
| `Device or resource busy` | Andere Programme und die serielle Konsole prüfen. |
| `Address already in use` | Läuft die Demo oder der Dienst schon? `ss -ltn` zeigt belegte Ports. |
| `RX handshake` endet sofort | Bis zu neun Leser sind möglich. Nicht benötigte Verbindungen schließen. |
| `no RX data` | Den gewählten Anschluss, die Konfiguration der Platine und den Datenempfang prüfen. |
| `Exec format error` | CPU-Architektur und Download vergleichen. |

## Update und Entfernung

Für ein Update die bisherige Programmdatei sichern, das neue Archiv separat prüfen, den Dienst stoppen, nur das Programm ersetzen und den Dienst wieder starten. Vorhandene Einstellungen und Schlüssel behalten. Nach dem Update den Empfang erneut prüfen.

Um eine nach dieser Anleitung eingerichtete Installation zu entfernen, führe die folgenden Befehle aus. Dienstkonto, eigene Einstellungen und Schlüssel bleiben erhalten.

```sh
sudo systemctl disable --now heatronic-proxy
sudo rm /etc/systemd/system/heatronic-proxy.service
sudo systemctl daemon-reload
sudo rm /usr/local/bin/heatronic-proxy
```
