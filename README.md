# HSP-NINA

NINA-Plugin für HomeSphere. [NINA](https://warnung.bund.de) ist die Warn-App des Bundesamts für Bevölkerungsschutz und
Katastrophenhilfe (BBK). Das Plugin holt die amtlichen Warnmeldungen für von Ihnen gewählte Regionen nach HomeSphere: Sie sehen aktive
Warnungen und können bei einer neuen Warnung Automationen und Benachrichtigungen auslösen. Plugin-ID: `nina`.

Quellen der Meldungen sind (je nach Region und Lage) das Modulare Warnsystem des Bundes (MoWaS), der Deutsche Wetterdienst (DWD),
die Hochwasserzentralen (LHP), die Polizei sowie die Dienste KATWARN und BIWAPP. Das Plugin braucht weder Konto noch Schlüssel.

## Was es kann

Je Region ein Gerät **NINA <ARS>** (umbenennbar) mit diesen Werten:

| Wert | Art | Inhalt |
|---|---|---|
| Warnung aktiv | Binärsensor | an, sobald mindestens eine Warnung aktiv ist |
| Anzahl Warnungen | Sensor | Zahl der aktiven Warnungen; in den Zusatzdaten die Liste aller (`id`, `headline`, `severity`, `sent`, `expires`, `provider`) |
| Höchste Warnstufe | Sensor | `none`, `minor`, `moderate`, `severe`, `extreme` (angezeigt als Keine/Gering/Mäßig/Schwer/Extrem bzw. in Englisch) |
| Warnung: Überschrift, Beschreibung, Handlungsempfehlung, Absender | Textsensoren | die schwerste, bei gleicher Stufe die neueste Warnung; Texte über 255 Zeichen sind im Wert gekürzt, der volle Text steht in den Zusatzdaten (`full`) |
| Warnung: Beginn, Ende | Sensoren (Zeitpunkt) | Beginn und Ablauf dieser Warnung |
| Neue Warnung | Ereignis | einmal je neuer Warnung (siehe unten) |

Die Namen folgen der Systemsprache (Deutsch oder Englisch). Das Plugin ist nur lesend.

### Das Ereignis „Neue Warnung“

Der **Ereignisname ist die Warnstufe** (`minor`, `moderate`, `severe`, `extreme`), damit sich eine Automation direkt auf eine Stufe
beschränken lässt. In den Zusatzdaten des Ereignisses stehen `id`, `headline`, `severity`, `provider` und `region` (die ARS).

- Es feuert **einmal** je neuer Warnungs-ID und **noch einmal, wenn die Stufe steigt** (z. B. Minor → Severe). Sinkt die Stufe oder
  verschwindet die Warnung und kommt wieder, feuert es nicht erneut.
- Gleichzeitig neue Warnungen feuern nacheinander, die älteste zuerst.
- Nach einem **Neustart** feuern bereits bekannte Warnungen nicht erneut: Das Plugin merkt sich die gemeldeten IDs im
  Datenverzeichnis des Plugins (`seen.json`, nur für den Plugin-Benutzer lesbar, Einträge verfallen 7 Tage nach dem letzten
  Auftreten). Was während einer Ausfallzeit neu hinzukam, feuert beim nächsten Start.
- Die **erste Abfrage einer Region** (neu eingerichtet, Datei fehlt oder ist beschädigt, kein Datenverzeichnis) meldet nichts, sie
  merkt sich nur. Dasselbe gilt nach dem Ändern von Warnstufe, DWD- oder Entwarnungs-Einstellung, damit keine Flut von „neuen“
  Meldungen entsteht.

## Installation

In HomeSphere unter **Verwaltung → Erweiterungen → Plugins → Von GitHub installieren** die Repo-URL
`https://github.com/Code-Sphere-Development/HSP-NINA` eintragen. HomeSphere lädt das Paket des neuesten Releases für die eigene
Plattform (linux/amd64, linux/arm64 oder darwin/arm64), installiert es deaktiviert und sucht danach regelmäßig nach neuen Releases. Die
Pakete sind nicht signiert: nur aus diesem Repo installieren.

## Einrichtung

### Den Regionalschlüssel (ARS) finden

Der Amtliche Regionalschlüssel ist ein 12-stelliger Schlüssel (z. B. `091620000000` für die Stadt München). Die amtliche Liste liefert
das [XRepository](https://www.xrepository.de/api/xrepository/urn:de:bund:destatis:bevoelkerungsstatistik:schluessel:rs_2021-07-31/download/Regionalschl_ssel_2021-07-31.json)
(Spalten *Schlüssel* und *Name*); Statistikportale und Wikipedia nennen ihn je Kreis ebenfalls.

NINA liefert Daten **nur auf Kreisebene**. Deshalb zählen nur die ersten fünf Stellen (Land, Regierungsbezirk, Kreis); die **letzten sieben
Stellen werden durch Nullen ersetzt**. Das Plugin erledigt das selbst: Sie dürfen den Schlüssel Ihrer Gemeinde (`091621234567`), den
Kreisschlüssel (`091620000000`) oder nur die fünf Stellen (`09162`) eintragen, alles wird zu `091620000000`. Zwei Einträge, die zum
selben Kreis führen, zählen einmal. Den Ortsnamen löst das Plugin nicht auf (dafür wäre die große Schlüsselliste nötig): das Gerät heißt
`NINA <ARS>` und lässt sich umbenennen. HomeSphere stellt den Standort des Hauses den Plugins nicht zur Verfügung, „Region aus Standort“
gibt es deshalb nicht.

### Einstellungen

In der Verwaltung unter Plugins → NINA Warnungen:

| Einstellung | Bedeutung |
|---|---|
| `regions` | 1–10 Regionen, eine je Zeile (12 Stellen, oder die ersten 5) |
| `poll_minutes` | Abfrageintervall in Minuten, 1–60, Standard 5 |
| `min_severity` | niedrigste berücksichtigte Stufe: `minor` (Standard), `moderate`, `severe`, `extreme` |
| `include_dwd` | Wetterwarnungen des DWD einbeziehen, Standard an (sie können häufig sein) |
| `ignore_all_clear` | Entwarnungen (`msgType` Cancel oder Überschrift „Entwarnung …“) ignorieren, Standard an |

Corona- und andere ältere Meldungsarten ruft das Plugin gar nicht ab.

Die Plugin-Aktionen (nur Administratoren) sind `status` (je Region: Zahl der Warnungen, letzter Fehler, letzte Abfrage) und `refresh`
(sofort abfragen, aber nie öfter als einmal je Minute und Region).

## Beispiel: Push bei einer neuen schweren Warnung

Automation mit dem Auslöser **Ereignis** auf dem Gerät „NINA 091620000000“, Ereignis „Neue Warnung“, Ereignisse `severe` und `extreme`,
und der Aktion „Benachrichtigung senden“ mit dem Text aus dem Ereignis (Überschrift: `headline`). Wer bei jeder Stufe benachrichtigt werden
will, wählt alle vier Ereignisse. Zusätzlich lässt sich der Binärsensor „Warnung aktiv“ als Bedingung oder für ein Dashboard-Widget
(z. B. rote Kachel, wenn an) verwenden.

## Wie das Plugin die API nutzt

- `GET https://warnung.bund.de/api31/dashboard/<ARS>.json` je Region und Abfrage (öffentlich, ohne Anmeldung; Beschreibung der API:
  <https://nina.api.bund.dev>).
- `GET /warnings/<id>.json` für die Details, **nur für neue oder geänderte Meldungen** (Schlüssel: ID und `hash` der Meldung). Unveränderte Meldungen
  kosten keine weitere Anfrage. Meldungen unterhalb der eingestellten Stufe, DWD-Meldungen bei ausgeschaltetem DWD und Entwarnungen werden
  schon anhand der Übersicht verworfen, ohne Details.
- Das Intervall ist mindestens eine Minute je Region. Antwortet der Server mit `ETag` oder `Last-Modified`, fragt das Plugin bedingt
  (`If-None-Match`, `If-Modified-Since`); Antworten sind auf 4 MiB, jede Anfrage auf 20 Sekunden begrenzt, Weiterleitungen zu anderen Hosts
  werden nicht gefolgt.
- Ein einzelner fehlgeschlagener Abruf lässt die Werte stehen; erst der dritte in Folge macht sie „nicht verfügbar“. Je Zustandswechsel gibt es
  eine Warnung im Log, nicht je Abfrage. Eine unbekannte ARS meldet sich als HTTP 404.

## Grenzen

- **Kein Ersatz für amtliche Warnwege.** Das Plugin verspätet sich um das Abfrageintervall (Standard bis zu 5 Minuten) plus die
  Verzögerung des Servers. Warn-App, Cell Broadcast, Sirenen und Rundfunk bleiben maßgeblich; verlassen Sie sich im Ernstfall nicht auf eine
  Automation.
- Daten gibt es nur auf Kreisebene; eine Warnung für eine Nachbargemeinde im selben Kreis erscheint auch bei Ihnen.
- Ist NINA nicht erreichbar, gibt es keine neuen Meldungen (die Werte werden dann „nicht verfügbar“).
- Erscheint eine Meldung bei einem Update unter neuer ID (MoWaS hängt eine Laufnummer an), feuert das Ereignis erneut.

## Datenquelle

Die Warnmeldungen stammen aus NINA des Bundesamts für Bevölkerungsschutz und Katastrophenhilfe (BBK) und seiner Partner (MoWaS, Deutscher
Wetterdienst, Länderhochwasserportal, Polizei, KATWARN, BIWAPP). Sie dürfen laut BBK nur inhaltlich unverändert und nicht zu gewerblichen
Zwecken verwendet werden; maßgeblich ist <https://warnung.bund.de>. Das Plugin ist ein inoffizielles Community-Projekt ohne Verbindung zum BBK.

## Entwicklung

```sh
make build                                  # plugin/plugin-nina
go test ./...                               # Tests nutzen nur lokale Fake-Server, nie die echte API
make check SMARTHOME=/pfad/zu/smarthome     # Paket prüfen
make package SMARTHOME=/pfad/zu/smarthome   # Pakete in dist/
```

`go.work` (nicht versioniert) verweist für die Entwicklung auf das SDK im lokalen HomeSphere-Checkout; ein Release baut gegen das SDK des
HomeSphere-Repos (siehe `.github/workflows/release.yml`). Ein Release entsteht mit einem Tag `v<Version>` gleich der Version in `plugin/plugin.yaml`.
