# FW100 control for hot water and clock adjustment

[Overview](../README.en.md) · [Deutsch](wws.md) · [Check and set the clock](#fw100-clock) · [Automatic adjustment](#automatic-clock-adjustment)

**Experimental.** For monitoring use [read-only mode](installation.en.md). The optional control path targets an FW100 with a hot water cylinder and a Pitiny already configured for transmission. Other controllers, operating modes and bus addresses are unverified.

The physical controller decides whether to heat the cylinder. A request can start the burner and pump. There is no remote cancellation through this proxy. Do not send requests if there is a fault or the installation is unknown. Stay at the controller for the first test.

## Local opt-in

Stop the running proxy before switching. These steps assume a foreground process running as your own user. Verify the device path. Run the first three commands once in the extracted package outside any public source directory. The key consists of 32 random binary bytes. The last command starts the proxy.

```sh
mkdir -m 700 wws-local
(umask 077; set -C; head -c 32 /dev/urandom > wws-local/control.key)
chmod 400 wws-local/control.key
./heatronic-proxy -device /dev/ttyAMA0 -wws-key wws-local/control.key
```

The key must be a regular file owned by the process user with mode `0400` or `0600`. An invalid key prevents startup. Without `-wws-key` the serial device opens read-only and TCP 8089 stays closed. For systemd use a protected directory outside `/home` and `/tmp` and make the service account the file owner.

Open another terminal in the same directory and check readiness with Python 3.

```sh
python3 examples/wws.py wws-local/control.key
```

`PROBE` only inspects traffic already received. `WAIT_BUS` can be normal at startup. Wait for the next device list. `READY` confirms recent traffic and the expected device bits. It does not confirm transmit capability or compatibility with your heating system.

| Example option | Effect |
| --- | --- |
| none | `PROBE` stays passive. |
| `--status` | `STATUS` actively queries the operating mode without requesting a charge. |
| `--start` | Requests a real hot water charge only after you type `START`. |

## Read stored settings locally

After local setup, append one of these flags to the example command, e.g. `python3 examples/wws.py wws-local/control.key --hc1`. The client queries the FW100 without changing any settings.

| Option | Data | Bytes |
| --- | --- | --- |
| `--hc1` | Heating circuit 1 settings (`0x0165`) | 21 |
| `--dhw-week` | Hot water schedule (`0x01FB`) | 84 |
| `--circ-week` | Circulation schedule (`0x020F`) | 84 |

The reply contains `DATA_` followed by the verified payload in hex. Weekly schedules require four complete replies. Treat errors as unknown. On `NO_REPLY` a reply was missing. The proxy does not retry the read automatically. For a backup, read twice and compare with the menu. A stored program can be inactive. Keep schedules private. Other receivers on the data port also see bus responses.

## Interpreting results

- `AUTO` indicates automatic mode. `ACTIVE` means the function is already active.
- `CONFIRMED` confirms the mode. The burner may remain off if the cylinder is hot enough.
- `START_UNCONFIRMED` means the outcome is uncertain. Check the controller first, including after any disconnect. Do not implement automatic client retries.
- For `BUSY`, `BUS_NOT_READY`, `NO_REPLY`, `UNSAFE_MODE`, `OTHER_MODE` or `BLOCKED`, check the controller or logs.

The proxy checks adapter type, transmit mode, address `0x0D` and a direct reply from the FW100 (`0x10`). A start requires the expected automatic mode response. If confirmation is missing after two seconds, it checks the mode again. At most three retries are permitted, each requiring fresh evidence. The proxy does not change setpoints or schedules.

### Automatic cylinder mode with solar heating

In [telegram 0x01D3](https://github.com/emsesp/EMS-ESP32/discussions/2860#discussioncomment-15395821), the first data byte is the operating mode. The second reports the hot water temperature reduction in tenths of a kelvin. The third reports the thermal disinfection status.

For starts and retries, the proxy requires automatic cylinder mode (`00`) and disinfection status `00`. It accepts a reduction from 0 to 20 K as specified in the [FW100 manual, page 44](https://junkers-de-de.boschhc-documents.com/download/pdf/file/6720613411.pdf#page=44). For example, `00 32 00` means automatic mode with a 5.0 K reduction. The solar settings stay unchanged.

## Optional network access

`-listen` alone only exposes the raw data stream. With `-wws-key`, `-listen` and `-wws-client` together, port 8089 also accepts one private client IP. `STATUS` remains local. The protocol authenticates requests and replies without encrypting their contents. See the [protocol](development.md#control-protocol) and [security notes](../SECURITY.md).

To disable control, wait for the request to finish and restart the proxy without `-wws-key`, `-wws-client`, `-clock-sync-zone` and `-clock-auto`. This will not cancel a charge already accepted by the controller.

## FW100 clock

**Experimental.** Adjusting the FW100 clock may skip or repeat a scheduled change. Choose a time well away from heating, hot water or circulation transitions. Clock rate calibration stays unchanged.

Existing hot water installations keep clock control disabled. Add `-clock-sync-zone Europe/Berlin` to the proxy startup options to enable both local clock operations, replacing the example with the controller's time zone. The [local control key](#local-opt-in) is required and also enables hot water control. Only connections from `127.0.0.1` can use the clock operations. [Automatic adjustment](#automatic-clock-adjustment) stays off by default.

The following command queries the controller identity and time without changing either.

```sh
python3 examples/wws.py wws-local/control.key --clock-check
```

`CLOCK_SLOW_180S` means the reported time is three minutes behind. `CLOCK_FAST_60S` means one minute ahead. A direct reply may contain an older value. Use regular time broadcasts for precise comparisons. A difference of less than ten seconds returns `CLOCK_OK` and leaves the clock alone.

To request one adjustment, the example client below first checks the difference and asks you to type `SYNC`. The proxy then repeats all preconditions and takes the time from the Linux host.

```sh
python3 examples/wws.py wws-local/control.key --clock-sync
```

- The controller must report product ID 105, the same date and a valid weekday. The Linux clock must be synchronized. Corrections exceeding ten minutes are blocked, as are adjustments within ten minutes of midnight or a time zone transition.
- `CLOCK_UNSYNCED` indicates a problem with time synchronization or the kernel status query. `CLOCK_BLOCKED` indicates a failed calendar or time check.
- After sending the adjustment, the proxy waits up to 3.8 seconds for the adapter and bus acknowledgements followed by the FW100 time broadcast. It reports `CLOCK_CONFIRMED` if that time is within five seconds of the host clock. It sends no follow-up read request. `CLOCK_REJECTED` indicates rejection on the bus. If the connection drops or the result is `CLOCK_UNCONFIRMED`, check the physical controller. The proxy never retries an adjustment.

### Automatic clock adjustment

**Off by default.** To enable it, add `-clock-auto` to an existing proxy configured with `-wws-key` and `-clock-sync-zone Europe/Berlin`, using your controller's time zone. Remove just `-clock-auto` and restart the proxy to return to manual operation. The proxy does not know the schedule. An adjustment may skip or repeat a scheduled change.

1. The FW100 broadcasts its time about once a minute. Two consecutive broadcasts must both be **more than 15 seconds** ahead or both more than 15 seconds behind. Exactly 15 seconds does not qualify. This threshold is fixed.
2. A gap, invalid reading or change of direction resets the count. Only broadcasts count. Direct time replies can carry an older value.
3. The proxy checks the adapter, controller identity and time source. With the bus available and checks passed, it sets the controller once to the host's current local time. Confirmation requires both acknowledgements and a fresh broadcast within five seconds of host time, as for manual adjustment.

Look for `FW100 CLOCK_AUTO` in the service log. If a preflight query times out, the proxy waits ten minutes before counting fresh reports. An unsupported controller ID pauses automatic adjustment. In both cases the clock has not been set.

After `CLOCK_UNCONFIRMED` or `CLOCK_REJECTED`, automatic adjustment stays paused even if the offset persists. Check the physical controller first. A confirmed manual adjustment releases the pause. A query or `CLOCK_OK` alone leaves it in place. The pause lives in RAM. Restarting the proxy starts the count from scratch.
