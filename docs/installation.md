# Auf dem Raspberry Pi starten

[Zur Übersicht](../README.md) · [English](installation.en.md)

## Download

Öffne ein Terminal auf dem Raspberry Pi. Die Befehle setzen ein Linux-System mit `curl`, `tar` und `sha256sum` voraus. Starte in einem leeren Ordner. Der folgende Block wählt das Paket anhand von `uname -m` aus, lädt es von GitHub, prüft die Prüfsumme und entpackt es. Dafür sind keine Administratorrechte nötig.

```sh
(
  set -eu
  case "$(uname -m)" in
    armv6l)         cpu=armv6 ;;
    armv7l|armv8l)  cpu=armv7 ;;
    aarch64|arm64)  cpu=arm64 ;;
    x86_64)         cpu=amd64 ;;
    *) echo "Unsupported CPU" >&2; exit 1 ;;
  esac
  base=https://github.com/mschlappa/heatronic-proxy/releases/download/v0.1.1
  file=heatronic-proxy-linux-$cpu.tar.gz
  curl -fLO "$base/$file"
  curl -fLO "$base/SHA256SUMS"
  grep -F "  $file" SHA256SUMS | sha256sum -c -
  tar -xzf "$file"
)
```

Bei einer Fehlermeldung zuerst die Ursache beheben. Nach erfolgreicher Prüfung steht neben dem Dateinamen `OK`. Wechsle dann in den entpackten Ordner.

```sh
cd heatronic-proxy
./heatronic-proxy -version
```

Für einen manuellen [Download](https://github.com/mschlappa/heatronic-proxy/releases/tag/v0.1.1) gilt folgende Zuordnung.

| Ausgabe von `uname -m` | Paket | Typischer Einsatz |
| --- | --- | --- |
| `armv6l` | `linux-armv6` | Pi 1, erster Pi Zero |
| `armv7l` oder `armv8l` | `linux-armv7` | Pi 2 und neuere Modelle mit 32-Bit-Kernel |
| `aarch64` | `linux-arm64` | Pi mit 64-Bit-Kernel |
| `x86_64` | `linux-amd64` | Linux-PC, etwa zum Ausprobieren |

Noch keine Platine? Probiere zuerst die [Demo](../README.md#erste-schritte-ohne-heizung).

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
