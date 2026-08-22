# WL Breaker (`mir-tunnel`)

Magisk-модуль для Android: цепочка **vk-tunnel (vk-turn-proxy)** → **sing-box** → локальный **парсер подписок** (`proxy_parser_raw`) с проверкой прокси через **Xray / sing-box**, обход типичного VPN Android (`tun0`) для исходящих проверок и обновлений, фоновое обновление подписок по расписанию и балансировка узлов через Clash API.

Версия модуля задаётся в `module.prop` (на момент документации: **3.0**, `versionCode=39`).

---

## Содержание

1. [Назначение](#назначение)
2. [Архитектура](#архитектура)
3. [Компоненты](#компоненты)
4. [Структура репозитория](#структура-репозитория)
5. [Требования](#требования)
6. [Установка](#установка)
7. [Конфигурация](#конфигурация)
8. [Поведение при загрузке (`service.sh`)](#поведение-при-загрузке-servicesh)
9. [Кнопка «Действие» в Magisk](#кнопка-действие-в-magisk)
10. [Фоновые циклы](#фоновые-циклы)
11. [Балансировка узлов (Clash API)](#балансировка-узлов-clash-api)
12. [Выбор сетевого интерфейса](#выбор-сетевого-интерфейса)
13. [HTTP API парсера](#http-api-парсера)
14. [Логи и диагностика](#логи-и-диагностика)
15. [Сборка ZIP и бинарников](#сборка-zip-и-бинарников)
16. [Обновление бинарников с GitHub](#обновление-бинарников-с-github)
17. [Android-приложение (без root)](#android-приложение-без-root)
18. [Типичные проблемы](#типичные-проблемы)
19. [Безопасность и приватность](#безопасность-и-приватность)
20. [Лицензия](#лицензия)
21. [Связанные проекты](#связанные-проекты)

---

## Назначение

- Поднять **VK tunnel** (клиент [vk-turn-proxy](https://github.com/cacggghp/vk-turn-proxy)) и отдать трафик в **sing-box** как VLESS/Reality к локальному порту.
- Через **SOCKS** sing-box качать **URL подписок**, разбирать `vless://`, фильтровать по подсетям, гонять кандидатов через **Xray / sing-box** (latency / speedtest), отдавать готовый список в **`/sub`** (base64 или plain) и/или записывать готовый конфиг sing-box в `box_singbox_output`.
- **Не слать** фоновые проверки и загрузки с GitHub через системный VPN (`tun0`), если включён «полный» VPN: используется **привязка к физическому интерфейсу** (Wi‑Fi / мобильные данные) в `curl`, в **sing-box** (`config.runtime.json` с `route.default_interface`) и в **JSON временного Xray** (`sockopt.interface`).
- Периодически **перевыбирать самый быстрый узел** в группе sing-box через Clash API (балансировщик).

---

## Архитектура

Схема в упрощённом виде:

```
[Интернет: подписки, GitHub, test URLs]
        ↑
        │  (исходящий NIC: wlan0 / rmnet… — не tun0, см. раздел про интерфейс)
        │
   ┌────┴────────────────────────────────────────────┐
   │ sing-box (SOCKS 127.0.0.1:1180)                 │
   │   inbound SOCKS → route → outbound vless       │
   │   → 127.0.0.1:9000 (vk-tunnel client)          │
   └────┬────────────────────────────────────────────┘
        │
   ┌────┴────────────┐
   │ vk-tunnel       │  PEER, VK_LINK из parser_subscriptions.json
   │ (client)        │  LISTEN 127.0.0.1:9000
   └────┬────────────┘
        │
   [VK / TURN / инфраструктура провайдера]

   proxy_parser_raw (:8080 по умолчанию)
        POST /refresh → качает подписки через SOCKS sing-box
                      → поднимает отдельные процессы xray/sing-box на каждого кандидата
        GET  /sub     → итоговый список vless://
        GET  /health  → JSON статуса
        GET  /config  → чтение/правка настроек (без секретов)
```

**Важно:** проверка каждого прокси идёт **отдельным процессом Xray / sing-box** с временным конфигом (не через цепочку sing-box→vk). Исходящий трафик этого процесса тоже привязывается к выбранному интерфейсу, если он известен (см. код `proxy_parser_raw`).

---

## Компоненты

| Компонент | Роль | Где лежит в модуле |
|-----------|------|-------------------|
| **client** | Бинарник vk-turn-proxy | `system/bin/client` |
| **sing-box** | SOCKS inbound + VLESS к локальному vk | `system/bin/sing-box` |
| **proxy_parser_raw** | HTTP-сервер, refresh, xray/sing-box тесты | `system/bin/proxy_parser_raw` (ставится в `/system/bin/` overlay) |
| **xray** | Тестирование одной VLESS-ноды за запуск | `system/bin/xray` |
| **config.json** | Конфиг sing-box (inbounds/outbounds/route) | корень модуля `/data/adb/modules/mir-tunnel/config.json` |
| **parser_subscriptions.json** | Единый конфиг модуля (подписки, probe, VK, SOCKS, Box, boot) | корень модуля |
| **box_config_template.json** | Шаблон Box TUN; outbounds подставляются из результатов refresh | корень модуля |
| **Скрипты** | Boot, Action, циклы, библиотека, балансировщик | `service.sh`, `action.sh`, `*.sh` в каталоге модуля |

Парсер написан на **Go** (`proxy_parser_raw/`). Геоданные для вшитых примеров могут лежать в `system/bin/geoip.dat`, `geosite.dat` (если включены в сборку).

---

## Структура репозитория

```
mir-tunnel/
├── module.prop              # id, имя, версия Magisk-модуля
├── service.sh               # Старт при загрузке (Magisk)
├── action.sh                # Точка входа кнопки «Действие» → action_menu.sh
├── action_menu.sh           # Меню громкости (2 раунда): refresh → движок probe
├── mir_tunnel_config.sh     # загрузка parser_subscriptions.json в shell
├── mir_tunnel_env.sh        # заглушка (не редактировать)
├── mir_tunnel_lib.sh        # ensure_vk/sing, refresh, iface, sing-box runtime, balance
├── mir_tunnel_keymenu.sh    # Выбор пунктов меню кнопками громкости
├── cycle_common.sh          # Общий цикл: parser → (VPN) → VK→sing→SOCKS → /refresh
├── cycle_action.sh          # Ручной цикл из меню «Действие»
├── cycle_refresh.sh         # Фон / по расписанию: тот же цикл
├── cycle_balance.sh         # Балансировщик: выбор самого быстрого узла (Clash API)
├── clean_subscription.sh    # Очистка /sub (перезапуск refresh, туннели не гасятся)
├── github_update.sh         # Скачивание sing-box, xray, client с GitHub
├── check_configs.sh         # Диагностика конфигов и цепочки без /refresh
├── config.json              # sing-box цепочка VK→SOCKS (отдельно от настроек модуля)
├── parser_subscriptions.json  # ЕДИНЫЙ конфиг: подписки, probe, VK, SOCKS, Box
├── box_config_template.json # Шаблон Box TUN (TUN + SOCKS + clash_api)
├── cidrwhitelist.txt        # Белый список подсетей (для фильтрации кандидатов)
├── pack.sh                  # Сборка ZIP + go build proxy_parser_raw
├── releases/                # Собранные ZIP модуля (`pack.sh` → mir-tunnel-<version>.zip)
├── tools/                   # Вспомогательные скрипты (например, adb_restart_vk_sing.sh)
├── android/                 # Android-приложение (Kotlin/Compose, без root) — в разработке
├── META-INF/…               # Установщик Magisk (или подтягивается pack.sh с сети)
├── system/bin/              # Бинарники модуля (sing-box, xray, client, geoip…)
└── proxy_parser_raw/        # Исходники Go-парсера
```

На устройстве после установки модуль обычно находится в:

**`/data/adb/modules/mir-tunnel/`**

---

## Требования

- **Android** с **root** и **Magisk** (или совместимый менеджер, понимающий стандартные Magisk-модули).
- Архитектура **arm64** для предсобранных бинарников в типичной сборке (см. `pack.sh`: `GOARCH=arm64`).
- Для части сценариев полезны **curl**, **nc** / toybox, **busybox** (Magisk часто кладёт busybox в `/data/adb/magisk`).
- Для режима `conf_file` (запись готового конфига sing-box) — установленный **sing-box** с Clash API (`/data/adb/box/`).

---

## Установка

1. Соберите ZIP (`./pack.sh`) или возьмите готовый `releases/mir-tunnel-<version>.zip`.
2. В приложении **Magisk** → **Модули** → **Установить из хранилища** → выберите ZIP.  
   Либо через ADB (от root):  
   `magisk --install-module /path/to/mir-tunnel-*.zip`
3. **Перезагрузка** устройства.
4. Отредактируйте **`parser_subscriptions.json`** (PEER, VK_LINK, URL подписок, probe) и при необходимости **`config.json`** (UUID sing-box к vk-tunnel).

Проверка: в каталоге модуля появляются логи; после загрузки в шторке / logcat — уведомления от **WL Breaker** (если `NOTIFY_ENABLE=1`).

---

## Конфигурация

### Один файл: `parser_subscriptions.json`

Все настройки модуля (подписки, probe, VK, SOCKS, Box, boot) — в **`parser_subscriptions.json`**.  
Shell подхватывает через `mir_tunnel_config.sh` → `proxy_parser_raw -export-shell`. Парсер читает тот же файл при каждом `/refresh`.

Основные ключи:

| Ключ | Описание |
|------|----------|
| `enabled_modes` | `["sub","conf_file"]` — режимы вывода: `sub` (веб `/sub`) и/или `conf_file` (запись `box_singbox_output`) |
| `peer`, `vk_link`, `listen` | Параметры vk-tunnel: PEER, ссылка VK, адрес прослушивания |
| `socks_host`, `socks_port` | Адрес SOCKS sing-box (по умолчанию `127.0.0.1:1180`) |
| `parser_listen`, `parser_refresh_url` | Адрес HTTP-парсера |
| `subscription_urls` | Массив URL подписок |
| `probe_engine` | Движок проверки узлов: `xray` или `sing-box` |
| `max_workers`, `probe_singbox_max_parallel` | Параллелизм проверки |
| `top_out` | Сколько узлов оставить в `/sub` после отбора |
| `target_subnets` | Подсети для фильтрации кандидатов |
| `box_singbox_template`, `box_singbox_output`, `box_singbox_service_script` | Шаблон/выход/сервис Box |
| `refresh_interval_sec` | Интервал фонового обновления (`0` — выключено) |
| `boot_start_vk`, `boot_initial_refresh`, `boot_initial_refresh_delay_sec` | Поведение при загрузке |
| `balance_enable`, `balance_interval_sec`, `balance_group`, `clash_api_addr`, `clash_api_secret` | Балансировщик через Clash API |
| `notify_enable` | Уведомления в шторке |
| `debug` | Подробное логирование |

Env (`MIR_TUNNEL_TOP_OUT`, `MIR_TUNNEL_TARGET_SUBNETS`, …) по-прежнему перекрывает JSON. **`mir_tunnel_env.sh` не редактировать** (заглушка).

### `config.json` — только sing-box цепочки VK

Отдельный JSON: SOCKS `:1180` → VLESS на vk-tunnel. **Не путать** с `box_singbox_output` (`/data/adb/box/sing-box/config.json` — его пишет парсер после probe).

### `box_config_template.json`

Шаблон Box TUN (TUN `proxy0` + SOCKS inbound + `experimental.clash_api`); outbounds группы `GLOBAL` подставляются из результатов refresh.

---

## Поведение при загрузке (`service.sh`)

После `sys.boot_completed` и короткой паузы:

1. **`mir_tunnel_sync_outbound_iface`** — выбор исходящего iface, запись **`$MODULE_PATH/.outbound_iface`**.
2. Если `enabled_modes` содержит только `conf_file` — HTTP-парсер **не стартует** (refresh идёт через `-once`).
3. Иначе **`mir_tunnel_ensure_parser`**: старт **`proxy_parser_raw`** и **ожидание TCP LISTEN** на порту (для `0.0.0.0:port` проверяется **`127.0.0.1:port`**).
4. Если парсер не поднялся или порт не открылся — **`ensure_vk` не вызывается** (нет бинарника в `/system/bin/` — **`exit 1`**).
5. Если **`boot_start_vk=1`** и парсер готов — **`ensure_vk`** (vk не дублируется, если уже жив и порт слушает).
6. Если **`refresh_interval_sec` > 0** — фоновый цикл обновления подписок по расписанию (epoch-планировщик).
7. Если **`balance_enable=1`** — фоновый цикл балансировки.
8. Если **`boot_initial_refresh=1`** — отложенный первый refresh через `boot_initial_refresh_delay_sec` секунд.

Для ручного теста без ожидания boot: **`MIR_TUNNEL_SKIP_BOOT=1`**.

---

## Кнопка «Действие» в Magisk

`action.sh` → **`action_menu.sh`**. Первый раунд (выбор громкостью, таймаут **`ACTION_MENU_VOL_SEC`**, по умолчанию 45 с):

1. **Громкость ВВЕРХ** — обновить подписки: второй раунд выбора **движка проверки узлов** (sing-box / Xray), затем `cycle_action.sh` в фоне.
2. **Громкость ВНИЗ** — диагностика **`check_configs.sh`**.
3. **Таймаут без нажатия** — **`github_update.sh`** (обновление бинарников).

Выбранный движок проверки сохраняется (`mir_tunnel_persist_probe_engine_choice`). Очистка подписки вручную: `su -c 'sh /data/adb/modules/mir-tunnel/clean_subscription.sh'`.

Режим **`MIR_TUNNEL_REFRESH_MODE=full|url`** задаётся в `mir_tunnel_env.sh` или экспортом перед запуском.

---

## Фоновые циклы

`cycle_action.sh` и `cycle_refresh.sh` используют общий **`cycle_common.sh`** → `mir_tunnel_cycle_refresh_core`:

1. **`mir_tunnel_ensure_parser`**.
2. Если поднят **`proxy0`/`tun0`** (Box/VPN) — сразу **`do_refresh`** через VPN, **VK/sing-box не поднимаются**.
3. Иначе при **`subscription_use_textproxy=true`** или недоступном **vk-tunnel** (нет `system/bin/client` / `MIR_TUNNEL_MODE_SUB_VK_DISABLED=1`) — **`do_refresh`** сразу через clearnet: подписки качаются через **Yandex turbopages** (bind к физическому интерфейсу, например `ccmni0`), probe — напрямую, без SOCKS-цепочки.
4. Только если turbopages выключен **и** vk-tunnel доступен — старый путь **`start_sing`** → ожидание SOCKS → **`do_refresh`** (`POST .../refresh?sync=1`), после успеха sing-box останавливается.

`cycle_refresh.sh` в фоне (из `service.sh`) выполняется с **`MIR_TUNNEL_REFRESH_QUIET=1`** — без лишних уведомлений в шторке, но логи и прогресс остаются.

---

## Балансировка узлов (Clash API)

Скрипт **`cycle_balance.sh`** периодически выбирает самый быстрый узел в группе sing-box (`BALANCE_GROUP`, по умолчанию `GLOBAL`) через Clash API:

- `GET <clash_api_addr>/proxies` → берёт группу `BALANCE_GROUP`;
- `GET /proxies/<name>/delay?url=<BALANCE_PROBE_URL>&timeout=<ms>` → меряет задержку каждого узла;
- `PUT /proxies/<group>` → выбирает самый быстрый.

Настройки: `balance_enable`, `balance_interval_sec`, `clash_api_addr` (`127.0.0.1:9090`), `clash_api_secret`, `balance_group`, `balance_probe_url`, `balance_probe_timeout_ms`.

---

## Выбор сетевого интерфейса

Цель: исходящие запросы **не уходили в `tun0`** (типичный Android VPN), а шли через **Wi‑Fi или мобильные данные**.

### Алгоритм (авто)

1. Если задан **`CURL_BIND_INTERFACE`** — используется он везде в shell и попадает в `.outbound_iface`.
2. Иначе разбор **`ip -4 -o addr show`**: интерфейсы с нормальной IPv4 (не `127.*`, не `169.254.*`), исключая **`lo`**, **`tun*`**, `dummy`, `docker`, `veth`, `wg*`, `zt*` и т.д.
3. Приоритет: **Wi‑Fi** (префикс `MIR_TUNNEL_WIFI_PREFIX`, по умолчанию `wlan`) → затем **сотовые** (`rmnet*`, `ccmni*` …) → затем **любой** оставшийся.

### Где применяется

| Место | Механизм |
|-------|----------|
| **`github_update.sh`** | `curl --interface=…` (или `proxy_parser_raw -http-get`) |
| **sing-box** | Копия `config.json` → **`config.runtime.json`**: `route.default_interface`, `override_android_vpn: false`, `auto_detect_interface: false` |
| **`proxy_parser_raw`** | Читает **`.outbound_iface`** / env; для прямого HTTP — `SO_BINDTODEVICE` (Linux); для **SOCKS** — маршрутизация sing-box |
| **Временный Xray** | В JSON outbound добавляется **`streamSettings.sockopt.interface`** |

Если iface **не удалось** выбрать, `config.runtime.json` не создаётся, sing-box стартует с исходным **`config.json`** (поведение как раньше — риск ухода в `tun` при полном VPN).

---

## HTTP API парсера

Бинарник: **`proxy_parser_raw`** (флаги: `-module`, `-listen`, `-singbox`, `-xray`, `-debug`, `-once`, `-export-shell`, `-http-get`).

| Метод | Путь | Описание |
|--------|------|----------|
| GET | **`/sub`**, **`/sub/`** | Текущий список прокси (plain или base64) |
| GET | **`/health`** | JSON: `ok`, `count`, `top_out`, `last_error`, `last_updated`, `vless_from_subs`, `candidates`, `passed_probe`, `log_file` |
| GET | **`/health/log`** | Скачивание лога (при настроенном токене — `?token=`) |
| GET | **`/probe/socks`** | Проверка SOCKS-цепочки (`?url=`, `?timeout_sec=`) |
| POST/GET | **`/refresh`** | Запуск обновления; `?sync=1`/`?wait=1` — дождаться конца; `?mode=full|url`; `?probe_engine=xray|sing-box` |
| GET | **`/refresh/status`** | Прогресс refresh: `running`, `phase`, `total`, `tested`, `passed`, `fetch_*` |
| GET/PUT/POST | **`/config`** | Чтение/изменение настроек: `subscription_urls`, `refresh_interval_sec`, `top_out`, `russia_exit_max`, `debug` |
| POST | **`/shutdown`** | Graceful shutdown процесса парсера |

Дополнительно парсер умеет IPC через Unix domain socket (`proxy_parser_raw.sock`) — см. `ipc_server.go`.

---

## Логи и диагностика

| Файл / источник | Содержимое |
|-----------------|------------|
| **`$MODULE_PATH/startup.log`** | Все сообщения **`log_lib`** (детальный флоу: vk, sing-box, iface, refresh, GitHub, balance…) |
| **`$MODULE_PATH/parser.log`** | stdout/stderr парсера |
| **`$MODULE_PATH/singbox.log`** | sing-box |
| **`$MODULE_PATH/vktunnel.log`** | vk-client |
| **`$MODULE_PATH/user_status.log`** | Краткая история уведомлений пользователю |
| **`$MODULE_PATH/.last_action_console.log`** | Консольный вывод последнего «Действия» |
| **logcat, тег `mir-tunnel`** | Дублирование **`log_lib`** и префикс `mir-tunnel:` из **`notify_user`** |

Поиск по логу:

```sh
su -c 'tail -n 200 /data/adb/modules/mir-tunnel/startup.log'
```

Диагностика без запуска refresh: `su -c 'sh /data/adb/modules/mir-tunnel/check_configs.sh'`.

---

## Сборка ZIP и бинарников

Требования: **bash**, **zip**, **Go** (для сборки `proxy_parser_raw` под Android arm64).

```sh
cd mir-tunnel
./pack.sh
```

Результат: **`releases/mir-tunnel-<version>.zip`** (версия из `module.prop`).

`pack.sh`:

- Проверяет инварианты модуля (`verify_module_invariants`).
- Прогоняет `go test ./...` и собирает **`proxy_parser_raw`** в **`system/bin/proxy_parser_raw`** (`CGO_ENABLED=0 GOOS=android GOARCH=arm64`, `-ldflags="-s -w"`).
- Упаковывает скрипты, `config.json`, `parser_subscriptions.json`, шаблон Box, `cidrwhitelist.txt`, дерево **`system/`** (включая client, sing-box, xray, dat-файлы).

Если **Go нет в PATH**, ZIP всё равно соберётся, но бинарник парсера нужно положить в **`system/bin/proxy_parser_raw`** вручную до упаковки.

---

## Обновление бинарников с GitHub

Скрипт **`github_update.sh`** (таймаут в меню «Действие»):

- [sing-box](https://github.com/SagerNet/sing-box) (android arm64 tarball)
- [Xray-core](https://github.com/XTLS/Xray-core) (android arm64 zip)
- [vk-turn-proxy](https://github.com/cacggghp/vk-turn-proxy) (`client-android-arm64`)

Переопределение URL клиента vk: **`UPDATE_URL_VK`** в `mir_tunnel_env.sh`.

---

## Android-приложение (без root)

В каталоге **`android/`** — Kotlin/Compose-приложение (в разработке), которое запускает тот же Go-ядро `proxy_parser_raw` в пользовательском пространстве Android (без root):

- бинарники кладутся в `jniLibs/arm64-v8a/` и запускаются через `ProcessBuilder`;
- VPN-режим через `VpnService` с защитой от зацикливания (`addDisallowedApplication`);
- UI: Home, Subscriptions, Nodes, Logs, Settings, VPN;
- взаимодействие с ядром через локальный HTTP API / Unix domain socket.

Это отдельный (no-root) способ запуска того же ядра; Magisk-модуль и приложение используют одну и ту же Go-логику.

---

## Типичные проблемы

| Симптом | Что проверить |
|---------|----------------|
| Нет парсера на порту | `parser.log`, `parser.pid`, не перекрывает ли другой процесс порт |
| SOCKS не поднимается | `singbox.log`, совпадение **порта** в `config.json` и **`socks_port`** |
| VK tunnel не слушает | `vktunnel.log`, `peer` / `vk_link` / `listen`, жив ли процесс по pid |
| `/refresh` падает по таймауту | Долгий full-тест; смотреть `parser.log`, уменьшить нагрузку (`mode=url`) |
| Всё уходит в VPN | Нет подходящего iface или не сработал `config.runtime.json` — проверьте `ip -4 -o addr`, задайте `CURL_BIND_INTERFACE` |
| Box не обновляется после refresh | `enabled_modes` должен содержать `conf_file`; проверить `box_singbox_output` и `box_singbox_service_script` |
| Балансировщик не работает | `clash_api_addr`/`clash_api_secret`/`balance_group`; включён ли clash_api в шаблоне Box |

---

## Безопасность и приватность

- Не храните в публичном репозитории **боевые** секреты: замените **UUID**, Reality-ключи, **VK_LINK**, **PEER**, **clash_api_secret** на свои значения **локально** или в приватной ветке.
- `github_update.sh` и парсер ходят на внешние URL (GitHub, подписки, test IP) — учитывайте политику сети и утечки метаданных.
- Локальный HTTP API слушает loopback и предназначен для локального приложения; не выставляйте его наружу без необходимости.

---

## Лицензия

MIT (см. `LICENSE`). Используемые компоненты распространяются под своими лицензиями.

---

## Связанные проекты

- [vk-turn-proxy](https://github.com/cacggghp/vk-turn-proxy) — клиент VK tunnel
- [sing-box](https://github.com/SagerNet/sing-box)
- [Xray-core](https://github.com/XTLS/Xray-core)
- [Magisk](https://github.com/topjohnwu/Magisk)
- [BOX](https://github.com/boxproxy/box/)
---
