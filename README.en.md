# Heatronic Proxy

[Deutsch](README.md) · **English** · [Downloads](https://github.com/mschlappa/heatronic-proxy/releases/latest) · [Installation](docs/installation.en.md)

A small Go program that lets several applications read the Heatronic bus of a Junkers heating system through one Raspberry Pi and one Pitiny board. A dashboard and a data logger can both listen at the same time.

```mermaid
flowchart TD
    H["Heating system · Heatronic bus"] --- P["Pitiny board · bus interface"]
    P -->|serial port| R["Raspberry Pi · Heatronic Proxy"]
    R -->|TCP 8088| A["Your dashboard"]
    R -->|TCP 8088| L["Your data logger"]
```

The heating controller continues to run independently. The proxy forwards raw bytes in order. A separate application decodes temperatures, draws charts or stores readings. No cloud account is required.

## Thanks to Norbert

Norbert ([@norberts1](https://github.com/norberts1)) designed the **Pitiny board** that connects the Raspberry Pi to the heating bus. See [hometop_ht_transceiver](https://github.com/norberts1/hometop_ht_transceiver) for the [Pitiny hardware files](https://github.com/norberts1/hometop_ht_transceiver/tree/master/hw/pitiny) and the board firmware.

Norbert also developed [hometop_HT3](https://github.com/norberts1/hometop_HT3), including the Python program [ht_proxy.py](https://github.com/norberts1/hometop_HT3/blob/master/HT3/sw/ht_proxy.py). This Go project implements the raw RX streaming interface. It uses the same board and firmware. Only one program should open the serial port.

## Try it without hardware

The demo runs on **Linux and macOS** (Apple silicon and Intel). It sends the letters `DEMO` to applications on the same computer so you can test the connection. Reading from a Pitiny and controlling hot water require Linux.

1. Use the [download script](docs/installation.en.md#download) or [download the package manually](docs/installation.en.md#manual-download). The archive includes a ready-to-run program. Neither Go nor Python is required for the demo.
2. Open a terminal in the extracted `heatronic-proxy` directory and start the demo.

```sh
./heatronic-proxy -demo
```

3. In a second terminal in the same directory, run the receiver check.

```sh
./heatronic-proxy -check
```

A successful check prints a line such as `RX OK (reader 1): 44 45 4D 4F`. The four bytes spell **DEMO**. No serial hardware is accessed. Stop the demo with `Ctrl+C` in the first terminal.

## Connect a Pitiny

The [installation guide](docs/installation.en.md) shows how to select the serial device on Linux, check reception and start the service at boot. It assumes an installed, configured Pitiny.

| Goal | Start here |
| --- | --- |
| Read data locally | `./heatronic-proxy` and `./heatronic-proxy -check` in a second terminal |
| Read raw bytes in your own program | [Short Python example](examples/read.py) via `python3 examples/read.py` |
| Share data on a trusted LAN | [Network access](docs/installation.en.md#network) using `-listen` |
| Request a one-time hot water charge on an FW100 | [Experimental control](docs/wws.en.md), disabled by default |
| Read circuit 1 settings and weekly hot water and circulation schedules | [Three local queries](docs/wws.en.md#read-stored-settings-locally) with the control key |
| Adjust the FW100 clock | [Manual](docs/wws.en.md#fw100-clock) or [automatic](docs/wws.en.md#automatic-clock-adjustment), each requires opt-in |

**Defaults** – Only local clients can connect. The serial port opens read-only. The raw stream is unencrypted and has no password. Restrict access to trusted networks.

## Data flow

- Up to nine clients can connect. Send exactly two ASCII bytes `RX` without a newline. Consume exactly one ASCII digit from `1` to `9` as the reader ID. All following bytes are payload.
- The proxy groups small reads in RAM for up to 50 ms. TCP reads can contain several telegrams or part of a telegram.
- No local archive is written. Readers receive new bytes only. Disconnects can cause gaps. A reader whose queue fills up is disconnected.
- Optional control inspects responses before batching. There is no arbitrary bus write interface.

## Build from source

From the repository root with Go 1.24 or newer. Serial access requires Linux. Demo mode also runs on macOS.

```sh
go test ./...
go build -trimpath -o heatronic-proxy ./cmd/heatronic-proxy
./heatronic-proxy -demo
```

[Development and tests](docs/development.md) · [Security](SECURITY.md)

## Licenses and trademarks

Heatronic Proxy uses the [MIT license](LICENSE). All packages include the Go license in `GO-LICENSE` and [additional license notices](THIRD-PARTY-NOTICES.txt). Keep these files with the program when redistributing it. Norbert’s linked projects have their own licenses.

Heatronic Proxy is an independent open-source project with no affiliation with Bosch or Junkers. Product names identify compatible devices. All trademarks belong to their respective owners.
