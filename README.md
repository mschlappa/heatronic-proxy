# Heatronic Proxy

**Deutsch** · [English](README.en.md) · [Downloads](https://github.com/mschlappa/heatronic-proxy/releases/latest) · [Installation](docs/installation.md)

Ein kleines Go-Programm für den Raspberry Pi, das die Nachrichten einer Junkers-Heizung mit Heatronic-Bus an mehrere Programme verteilt. So können zum Beispiel eine Anzeige und ein Datenlogger gleichzeitig mitlesen. Eine einzige Pitiny-Platine genügt.

```mermaid
flowchart TD
    H["Heizung mit Heatronic-Bus"] --- P["Pitiny-Platine · liest die Bussignale"]
    P -->|serieller Anschluss| R["Raspberry Pi · Heatronic Proxy"]
    R -->|TCP 8088| A["Deine Anzeige"]
    R -->|TCP 8088| L["Dein Datenlogger"]
```

Der Heizungsregler arbeitet eigenständig weiter. Der Proxy reicht die empfangenen Bytes unverändert durch. Für Temperaturen, Diagramme und die dauerhafte Aufzeichnung brauchst du eine Anwendung, die diese Daten auswertet. Eine Heizungssteuerung oder Cloud-Anmeldung ist für den Empfang nicht nötig.

## Danke an Norbert

Norbert ([@norberts1](https://github.com/norberts1)) hat die **Pitiny-Platine** entwickelt. Sie verbindet den Raspberry Pi mit dem Heizungsbus. Sein Projekt [hometop_ht_transceiver](https://github.com/norberts1/hometop_ht_transceiver) enthält die [Hardware-Unterlagen zur Pitiny](https://github.com/norberts1/hometop_ht_transceiver/tree/master/hw/pitiny) und die Firmware, die auf der Platine läuft.

Von Norbert stammt auch [hometop_HT3](https://github.com/norberts1/hometop_HT3) mit dem Python-Programm [ht_proxy.py](https://github.com/norberts1/hometop_HT3/blob/master/HT3/sw/ht_proxy.py). Dieses Go-Projekt übernimmt die Verteilung der Rohdaten über dessen RX-Schnittstelle. Die Pitiny und ihre Firmware bleiben im Einsatz. Beide Programme dürfen den seriellen Anschluss nicht gleichzeitig benutzen.

## Erste Schritte ohne Heizung

Die Demo läuft auf **Linux und macOS** (Apple Silicon und Intel). Sie sendet die Buchstaben `DEMO` an Programme auf demselben Rechner. So kannst du die Verbindung testen. Echte Heizungsdaten über die Pitiny und WW-Sofort erfordern Linux.

1. Nutze das [Download-Skript](docs/installation.md#download) oder den [manuellen Download](docs/installation.md#manueller-download). Das Paket enthält ein fertiges Programm. Du brauchst weder Go noch Python für die Demo.
2. Öffne im entpackten Ordner `heatronic-proxy` ein Terminal und starte die Demo.

```sh
./heatronic-proxy -demo
```

3. Öffne ein zweites Terminal im gleichen Ordner und prüfe den Empfang.

```sh
./heatronic-proxy -check
```

Bei einem erfolgreichen Test erscheint etwa `RX OK (reader 1): 44 45 4D 4F`. Die vier Zahlen stehen für die Buchstaben **DEMO**. Der Test greift auf keine Hardware zu. Beende die Demo im ersten Terminal mit `Strg+C`.

## Mit der Pitiny arbeiten

Die [Schritt-für-Schritt-Anleitung](docs/installation.md) erklärt, wie du unter Linux den seriellen Anschluss auswählst, den Empfang prüfst und den Proxy beim Hochfahren startest. Eine bereits angeschlossene und eingerichtete Pitiny wird vorausgesetzt.

| Ziel | Einstieg |
| --- | --- |
| Nachrichten direkt auf dem Pi lesen | `./heatronic-proxy` und in einem zweiten Terminal `./heatronic-proxy -check` |
| Rohdaten in ein eigenes Programm einlesen | [Kurzes Python-Beispiel](examples/read.py) mit `python3 examples/read.py` |
| Messdaten im Heimnetz bereitstellen | [Netzwerkfreigabe](docs/installation.md#heimnetz) über `-listen` |
| Warmwasser sofort mit einem FW100 anfordern | [Experimentelle Zusatzfunktion](docs/wws.md), standardmäßig deaktiviert |
| Heizkreis 1, Warmwasser- und Zirkulationsprogramm auslesen | [Drei lokale Leseabfragen](docs/wws.md#einstellungen-lokal-lesen) mit Schlüssel |
| Uhr des FW100 abgleichen | [Manuell](docs/wws.md#uhr-des-fw100) oder [automatisch](docs/wws.md#automatischer-uhrabgleich), jeweils gesondert aktivieren |

**Grundeinstellung** – Nur der eigene Rechner erreicht den Proxy. Er öffnet den seriellen Anschluss nur zum Lesen. Der unverschlüsselte Empfangskanal hat keine Anmeldung mit Passwort. Gib ihn nur in einem vertrauenswürdigen Netz frei.

## Was passiert mit den Daten?

- Bis zu neun Leser schicken beim Verbinden die zwei ASCII-Zeichen `RX` ohne Zeilenumbruch. Der Proxy antwortet mit genau einer Ziffer von `1` bis `9`. Das nächste Byte gehört bereits zum Datenstrom.
- Der Proxy bündelt kleine Datenstücke für bis zu 50 ms im RAM. Die Reihenfolge bleibt erhalten. TCP-Blöcke können mehrere Nachrichten oder nur einen Teil einer Nachricht enthalten.
- Der Proxy schreibt kein Heizungsarchiv. Neue Leser sehen nur neue Daten. Bei einer Unterbrechung können Daten fehlen. Ein zu langsamer Leser wird getrennt, sobald seine Warteschlange voll ist.
- Die optionale Steuerung wertet Antworten schon vor der Bündelung aus. Es gibt keinen freien Schreibzugriff auf den Bus.

## Selbst bauen

Mit Go ab 1.24 im Quellverzeichnis. Die serielle Schnittstelle benötigt Linux. Die Demo funktioniert auch auf macOS.

```sh
go test ./...
go build -trimpath -o heatronic-proxy ./cmd/heatronic-proxy
./heatronic-proxy -demo
```

[Entwicklung und Tests](docs/development.md) · [Sicherheit](SECURITY.md)

## Lizenzen und Marken

Für Heatronic Proxy gilt die [MIT-Lizenz](LICENSE). Alle Pakete enthalten auch die Go-Lizenz in `GO-LICENSE` und [weitere Lizenzhinweise](THIRD-PARTY-NOTICES.txt). Gib diese Dateien zusammen mit dem Programm weiter. Für Norberts verlinkte Projekte gelten deren eigene Lizenzen.

Heatronic Proxy ist ein unabhängiges Open-Source-Projekt ohne Verbindung zu Bosch oder Junkers. Die Produktnamen beschreiben, mit welchen Geräten der Proxy funktioniert. Alle genannten Marken gehören ihren jeweiligen Inhabern.
