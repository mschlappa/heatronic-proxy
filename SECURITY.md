# Sicherheit · Security

**Deutsch.** In der Grundeinstellung liest der Proxy nur lokal. Der Datenstrom auf TCP 8088 ist unverschlüsselt und ohne Authentifizierung lesbar. Wer Zugriff hat, kann unter Umständen Rückschlüsse auf die Nutzung der Heizung ziehen. Begrenze den Zugriff auf vertrauenswürdige Clients. Keine Portweiterleitung ins Internet einrichten.

Die experimentelle Steuerung verwendet einen eigenen Schlüssel. Mit diesem Schlüssel lassen sich lokal Heizkreiseinstellungen und Zeitprogramme abfragen. Die Antworten sind auch auf dem unverschlüsselten Datenkanal sichtbar. Wer diesen besitzt und den Steuerport von einer zugelassenen Adresse erreicht, kann eine Warmwasserladung anfordern. Mit der Zusatzoption `-clock-sync-zone` können lokale Schlüsselinhaber außerdem die FW100-Uhr nachstellen. Auch ein Tunnel auf den lokalen Steuerport zählt als lokaler Zugriff. Die zusätzliche Option `-clock-auto` erlaubt dem Proxy selbst, die Uhr ohne Rückfrage zu stellen. Bei Verdacht auf Verlust den Steuerzugriff deaktivieren und den Schlüssel ersetzen.

Bitte melde Sicherheitsprobleme über [GitHubs private Meldung](https://github.com/mschlappa/heatronic-proxy/security/advisories/new). Keine Schlüssel, echten Busmitschnitte, IP-Adressen oder privaten Protokolle veröffentlichen.

**English.** By default the proxy is local and read-only. TCP 8088 streams unencrypted, unauthenticated data which may reveal heating usage patterns. Limit access to trusted clients. Never expose the ports to the internet.

The experimental control channel uses a separate key. Local key holders can query heating settings and schedules. The unencrypted data channel also carries the replies. Anyone with the key and access from an allowed address can request a hot water charge. With `-clock-sync-zone`, local key holders can also adjust the FW100 clock. A tunnel to the loopback control port counts as local access. The additional `-clock-auto` flag allows the proxy to set the clock without prompting. Disable control and rotate the key if you suspect exposure.

Use [private vulnerability reporting](https://github.com/mschlappa/heatronic-proxy/security/advisories/new) for security issues. Keep keys, real bus captures, IP addresses and private logs out of public reports.
