# FW100 bedienen – Warmwasser sofort und Uhrabgleich

[Übersicht](../README.md) · [English](wws.en.md) · [Uhr prüfen und stellen](#uhr-des-fw100) · [Automatischer Uhrabgleich](#automatischer-uhrabgleich)

**Experimentelle Funktion.** Für eine reine Anzeige genügt der [Lesebetrieb](installation.md). Dieser Abschnitt gilt für einen FW100 mit Warmwasserspeicher und einer bereits für das Senden eingerichteten Pitiny. Andere Regler, Betriebsarten und Busadressen sind nicht geprüft.

Der fest eingebaute Regler entscheidet über die Speicherladung. Eine Anforderung kann Brenner und Pumpe starten. Es gibt keinen Fernabbruch über den Proxy. Bei einer Störung oder unbekannter Anlagenkonfiguration keine Anforderung senden. Für den ersten Versuch am Regler bleiben.

## Lokal freischalten

Beende den laufenden Proxy vor dem Wechsel. Die folgenden Beispiele sind für einen Vordergrundprozess unter deinem Benutzerkonto. Prüfe den Gerätenamen. Führe die ersten drei Befehle einmalig außerhalb eines öffentlichen Quellverzeichnisses im entpackten Paket aus. Der Schlüssel besteht aus 32 zufälligen Binärbytes. Der letzte Befehl startet den Proxy.

```sh
mkdir -m 700 wws-local
(umask 077; set -C; head -c 32 /dev/urandom > wws-local/control.key)
chmod 400 wws-local/control.key
./heatronic-proxy -device /dev/ttyAMA0 -wws-key wws-local/control.key
```

Der Dienst akzeptiert eine reguläre Schlüsseldatei des Prozessbenutzers mit Modus `0400` oder `0600`. Bei einem ungültigen Schlüssel bricht der Start ab. Ohne `-wws-key` bleibt der Anschluss nur lesbar und TCP 8089 geschlossen. Für den systemd-Dienst gehört der Schlüssel in ein geschütztes Verzeichnis außerhalb von `/home` und `/tmp` und muss dem Dienstkonto gehören.

Öffne ein zweites Terminal im gleichen Ordner und prüfe mit Python 3 die Bereitschaft.

```sh
python3 examples/wws.py wws-local/control.key
```

`PROBE` wertet nur bereits empfangene Meldungen aus. `WAIT_BUS` kann direkt nach dem Start normal sein. Warte auf die nächste Geräteliste. `READY` bedeutet, dass der Proxy aktuelle Daten und die erwarteten Geräte gesehen hat. Es bestätigt weder die Sendefähigkeit noch die Eignung der Anlage.

| Option für das Beispiel | Wirkung |
| --- | --- |
| keine | `PROBE` bleibt passiv. |
| `--status` | `STATUS` fragt die Betriebsart aktiv über den Bus ab, ohne eine Ladung anzufordern. |
| `--start` | Erst nach Eingabe von `START` fordert das Programm eine echte Warmwasserladung an. |

## Einstellungen lokal lesen

Mit der [lokalen Einrichtung](#lokal-freischalten) und genau einer der folgenden Optionen fragt das Beispiel den FW100 direkt ab. Es ändert keine Einstellung.

| Option | Inhalt | Nutzbytes |
| --- | --- | --- |
| `--hc1` | Heizkreis 1, gespeicherte Einstellungen (`0x0165`) | 21 |
| `--dhw-week` | Warmwasserprogramm (`0x01FB`) | 84 |
| `--circ-week` | Zirkulationsprogramm (`0x020F`) | 84 |

Beispiel mit dem lokalen Schlüssel und dem Heizkreis

```sh
python3 examples/wws.py wws-local/control.key --hc1
```

Hinter `DATA_` stehen die geprüften Nutzbytes als Hexadezimalzahlen. Der Proxy gibt eine Woche erst aus, wenn alle vier Teile vorliegen. Bei `NO_REPLY` fehlte eine Antwort. Der Proxy wiederholt die Abfrage nicht automatisch. Bei einem Fehler bleibt das Ergebnis unbekannt. Für eine Sicherung zweimal lesen und die Ergebnisse mit dem Menü vergleichen. Gespeicherte Programme können inaktiv sein. Behandle die Schaltzeiten vertraulich. Auch andere Empfänger am Lesekanal sehen die Busantworten.

## Antworten verstehen

- `AUTO` ist die gemeldete Automatik. `ACTIVE` bedeutet, dass die Sofortfunktion bereits aktiv ist.
- `CONFIRMED` bestätigt den Betriebsmodus. Bei warmem Speicher kann der Brenner aus bleiben.
- `START_UNCONFIRMED` bedeutet, dass der Start unklar bleibt. Auch bei einer verlorenen Verbindung zuerst den Regler prüfen. Keine automatische Wiederholung durch den Client.
- `BUSY`, `BUS_NOT_READY`, `NO_REPLY`, `UNSAFE_MODE`, `OTHER_MODE` oder `BLOCKED` erfordern eine Prüfung vor Ort oder im Protokoll.

Der Proxy prüft Adaptertyp, Sendemodus und Adresse `0x0D` sowie eine direkte Antwort des FW100 (`0x10`). Er erlaubt einen Start nur bei der erwarteten Automatikantwort. Bleibt die Bestätigung aus, prüft er nach zwei Sekunden erneut den Zustand. Höchstens drei Wiederholungen sind bei jeweils eindeutiger Rückmeldung möglich. Der Proxy ändert weder Solltemperatur noch Zeitprogramm.

### Speicherautomatik mit Solarthermie

Im [Telegramm 0x01D3](https://github.com/emsesp/EMS-ESP32/discussions/2860#discussioncomment-15395821) steht das erste Nutzbyte für die Betriebsart. Das zweite meldet die Absenkung der Warmwassertemperatur in Zehntelkelvin. Das dritte beschreibt den Status der thermischen Desinfektion.

Für Start und Wiederholungen verlangt der Proxy Speicherautomatik (`00`) und Desinfektionsstatus `00`. Er akzeptiert die Absenkung im Bereich von 0 bis 20 K gemäß [FW100-Anleitung, Seite 44](https://junkers-de-de.boschhc-documents.com/download/pdf/file/6720613411.pdf#page=44). So bedeutet `00 32 00` Automatik mit 5,0 K Absenkung. Die Solareinstellung bleibt erhalten.

## Optionaler Netzwerkzugriff

`-listen` allein öffnet nur den Datenkanal im LAN. Erst mit `-wws-key`, `-listen` und `-wws-client` zusammen akzeptiert Port 8089 zusätzlich genau eine konfigurierte private Client-IP. `STATUS` bleibt lokal. Der Kanal authentifiziert Aufträge und Antworten, verschlüsselt aber keine Inhalte. Siehe [Protokoll](development.md#control-protocol) und [Sicherheit](../SECURITY.md).

Zum Deaktivieren beende den Proxy nach Abschluss des Auftrags und starte ihn ohne `-wws-key`, `-wws-client`, `-clock-sync-zone` und `-clock-auto` neu. Dies beendet keine bereits vom Regler übernommene Speicherladung.

## Uhr des FW100

**Experimentell.** Der FW100 führt die Uhr für seine Zeitprogramme. Eine Korrektur kann einen Schaltzeitpunkt überspringen oder wiederholen. Wähle dafür einen Zeitpunkt fern von Heizungs-, Warmwasser- und Zirkulationswechseln. Die Gangkorrektur im Menü bleibt unverändert.

Diese Funktion ist im bisherigen WW-Sofort-Betrieb gesperrt. Erst die zusätzliche Startoption `-clock-sync-zone Europe/Berlin` beim vorhandenen Proxy erlaubt beide Uhraufträge. Wähle die Zeitzone des Reglers. Der Schlüssel aus der [lokalen Einrichtung](#lokal-freischalten) ist erforderlich und schaltet auch WW-Sofort frei. Beide Uhraufträge sind auf `127.0.0.1` beschränkt. Der [automatische Abgleich](#automatischer-uhrabgleich) bleibt dabei aus.

Mit diesem Befehl fragt der Proxy die Kennung und Uhrzeit direkt ab. Er stellt die Uhr dabei nicht um.

```sh
python3 examples/wws.py wws-local/control.key --clock-check
```

Bei `CLOCK_SLOW_180S` liegt die gemeldete Zeit drei Minuten zurück, bei `CLOCK_FAST_60S` eine Minute voraus. Der FW100 kann auf direkte Anfragen einen älteren Wert liefern. Für genaue Vergleiche eignen sich seine regelmäßigen Zeitmeldungen. Unter zehn Sekunden Abweichung meldet der Proxy `CLOCK_OK` und lässt die Uhr unverändert.

Für eine einmalige Korrektur zeigt `--clock-sync` erst den Vergleich an. Nur die Eingabe von `SYNC` erlaubt dem Beispielprogramm, den Auftrag abzuschicken. Der Proxy prüft alle Voraussetzungen erneut und verwendet die eigene Rechnerzeit.

```sh
python3 examples/wws.py wws-local/control.key --clock-sync
```

- Erforderlich sind die FW100-Kennung 105, ein synchronisierter Linux-Rechner, ein gültiger Wochentag und dasselbe Datum. Bei mehr als zehn Minuten Abweichung sowie im Bereich von zehn Minuten um Mitternacht und die Zeitumstellung ist die Korrektur gesperrt.
- `CLOCK_UNSYNCED` weist auf den Zeitdienst oder die fehlende Abfrage des Kernelstatus hin. `CLOCK_BLOCKED` bedeutet, dass Zeit oder Kalender die Prüfung nicht bestanden haben.
- Nach dem Stellen wartet der Proxy bis zu 3,8 Sekunden auf beide Quittungen und die anschließende Zeitmeldung des FW100 an alle Teilnehmer. Weicht die gemeldete Zeit höchstens fünf Sekunden von der Rechnerzeit ab, meldet er `CLOCK_CONFIRMED`. Eine weitere Leseanfrage entfällt. `CLOCK_REJECTED` bedeutet Ablehnung am Bus. Bei `CLOCK_UNCONFIRMED` oder Verbindungsabbruch zuerst am FW100 nachsehen. Der Proxy wiederholt den Stellbefehl nie.

### Automatischer Uhrabgleich

**Standardmäßig aus.** Für den automatischen Abgleich ergänze beim bestehenden Proxy mit `-wws-key` und `-clock-sync-zone Europe/Berlin` die Option `-clock-auto`. Zum Abschalten entferne nur diese Option und starte den Proxy neu. Die manuelle Bedienung bleibt erhalten. Der Proxy kennt die programmierten Schaltzeiten nicht. Auch eine automatische Korrektur kann einen Schaltpunkt überspringen oder wiederholen.

1. Der FW100 sendet seine Uhrzeit ungefähr einmal pro Minute an alle Busteilnehmer. Zwei aufeinanderfolgende Meldungen müssen jeweils **mehr als 15 Sekunden** vorgehen oder beide mehr als 15 Sekunden nachgehen. Genau 15 Sekunden reichen nicht. Die Schwelle ist fest.
2. Bei einer Lücke, einer ungültigen Zeit oder einem Richtungswechsel beginnt die Zählung neu. Die Automatik verwendet ausschließlich Rundmeldungen. Eine direkte Zeitabfrage kann einen älteren Wert enthalten.
3. Der Proxy prüft Adapter, Reglerkennung und Zeitquelle. Bei freiem Bus und bestandenen Prüfungen stellt er die Uhr einmal auf die aktuelle Ortszeit des Rechners. Für die Bestätigung gelten die beiden Quittungen und die Grenze von fünf Sekunden wie beim manuellen Stellen.

Im Dienstprotokoll steht `FW100 CLOCK_AUTO` mit dem Ergebnis. Bleibt die Antwort bei der Vorprüfung aus, wartet der Proxy zehn Minuten, bevor er wieder Meldungen zählt. Bei einer fremden Reglerkennung pausiert die Automatik. In beiden Fällen wurde die Uhr noch nicht gestellt.

Bei `CLOCK_UNCONFIRMED` oder `CLOCK_REJECTED` bleibt die Automatik auch bei weiteren Abweichungen gesperrt. Prüfe zuerst die Uhr am Regler. Ein bestätigter manueller Stellvorgang gibt die Automatik wieder frei. Eine reine Abfrage oder `CLOCK_OK` genügt dafür nicht. Die Sperre liegt im RAM. Nach einem Neustart des Proxys beginnt die Zählung neu.
