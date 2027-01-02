# Warmwasser sofort mit dem FW100

[Übersicht](../README.md) · [English](wws.en.md)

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

Zum Deaktivieren beende den Proxy nach Abschluss des Auftrags und starte ihn ohne `-wws-key` und `-wws-client` neu. Dies beendet keine bereits vom Regler übernommene Speicherladung.
