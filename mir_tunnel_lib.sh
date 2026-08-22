# Общие функции для cycle_action / cycle_refresh / при необходимости других скриптов.
# Перед source: export MODULE_PATH=/data/adb/modules/mir-tunnel
#
# Инварианты (pack.sh verify_module_invariants): TMPDIR=/data/local/tmp в -once;
# probeTempDir; без auto parallel=4 при VPN; stop_workers_light в cycle_begin;
# abort_running_cycle при Действии (HTTP :8080 не гасим); passed=0 → exit 1; ipinfo 429 → unknwn_*;
# Box pause только MIR_TUNNEL_PROBE_PAUSE_BOX=1.

[ -z "$MODULE_PATH" ] && MODULE_PATH="${MODDIR:-/data/adb/modules/mir-tunnel}"
# shellcheck source=/dev/null
. "$MODULE_PATH/mir_tunnel_config.sh"

# Magisk/service часто дают урезанный PATH — curl/nc могут быть в /system/bin.
export PATH="/sbin:/system/sbin:/system/bin:/system/xbin:/vendor/bin:/product/bin:/odm/bin:/data/adb/magisk:$PATH"

LOG="${MODULE_PATH}/startup.log"
singbox_log=$MODULE_PATH/singbox.log
vktunnel_log=$MODULE_PATH/vktunnel.log
singbox_pid=$MODULE_PATH/singbox.pid
vktunnel_pid=$MODULE_PATH/vktunnel.pid

# Сначала бинарники из каталога модуля — иначе на прошивке часто другой /system/bin/client.
vktunnel_binary=$MODULE_PATH/system/bin/client
[ ! -x "$vktunnel_binary" ] && vktunnel_binary=/system/bin/client

# VK-tunnel в этой сборке отключён ([VK-TUNNEL DISABLED] в коде: start_vk/ensure_vk закомментированы).
# Бинарник system/bin/client при этом может лежать на месте (упакован в модуль), но цепочка SOCKS→VK
# физически не работает — единственный признак «VK недоступен» это константа ниже (пользователь её не задаёт).
# При повторном включении VK (раскомментировать start_vk в mir_tunnel_lib.sh) — выставить 0.
MIR_TUNNEL_MODE_SUB_VK_DISABLED="${MIR_TUNNEL_MODE_SUB_VK_DISABLED:-1}"
singbox_binary=$MODULE_PATH/system/bin/sing-box
[ ! -x "$singbox_binary" ] && singbox_binary=/system/bin/sing-box
config_json=$MODULE_PATH/config.json
# Последний выбор Xray/sing-box в меню «Действия»; do_refresh подставляет в POST, если нет MIR_TUNNEL_PROBE_ENGINE в env.
MIR_TUNNEL_PROBE_ENGINE_STATE="${MODULE_PATH}/.probe_engine_choice"

# logcat: тег mir-tunnel (смотреть: adb logcat -s mir-tunnel:I или в терминале с root тем же фильтром).
# Окно «Логи» в Magisk — в основном magisk.log; строки [mir-tunnel] туда попадают при MIR_TUNNEL_LOG_MAGISK=1 (см. action_menu).
mir_tunnel_append_magisk_log() {
  _mm=$1
  _mag=/data/adb/magisk.log
  if [ ! -e "$_mag" ] && [ -w /data/adb ] 2>/dev/null; then
    : >>"$_mag" 2>/dev/null || true
  fi
  [ -w "$_mag" ] 2>/dev/null || return 0
  echo "$_mm" >>"$_mag" 2>/dev/null || true
}

mir_tunnel_android_log() {
  _lm=$1
  if [ -x /system/bin/log ]; then
    /system/bin/log -p i -t mir-tunnel "$_lm" 2>/dev/null && return 0
  fi
  if command -v log >/dev/null 2>&1; then
    log -p i -t mir-tunnel "$_lm" 2>/dev/null && return 0
  fi
  return 1
}

# Текущее время (epoch). На Android обычно: toybox/busybox date +%s.
mir_tunnel_now_epoch() {
  date +%s 2>/dev/null
}

# Ждать до epoch-дедлайна короткими sleep 60s (Doze не «съедает» час).
# Heartbeat по реальному времени, не по числу завершённых sleep.
mir_tunnel_wait_until_epoch() {
    _deadline=$1
    _heartbeat=${2:-0}
    _label=${3:-жду}
    case "$_deadline" in
      ''|*[!0-9]*) return 1 ;;
    esac
    case "$_heartbeat" in
      ''|*[!0-9]*) _heartbeat=0 ;;
    esac
    if [ "$_heartbeat" -eq 0 ]; then
        _now=$(mir_tunnel_now_epoch)
        [ -z "$_now" ] && return 1
        _left=$((_deadline - _now))
        [ "$_left" -le 0 ] && return 0
        sleep "$_left"
        return 0
    fi
    _last_hb=0
    while true; do
      _now=$(mir_tunnel_now_epoch)
      [ -z "$_now" ] && { sleep 60; return 1; }
      [ "$_now" -ge "$_deadline" ] && return 0
      _left=$((_deadline - _now))
      _s=60
      [ "$_left" -lt "$_s" ] && _s=$_left
      sleep "$_s"
      _now=$(mir_tunnel_now_epoch)
      [ -z "$_now" ] && continue
      if [ "$_heartbeat" -gt 0 ]; then
        if [ "$_last_hb" -eq 0 ] || [ $((_now - _last_hb)) -ge "$_heartbeat" ]; then
          _remain=$(( (_deadline - _now) / 60 ))
          [ "$_remain" -lt 0 ] && _remain=0
          log_lib "[bg_refresh] $_label: осталось ~${_remain} мин"
          _last_hb=$_now
        fi
      fi
    done
  }

# Короткие sleep (fallback без date +%s). $2 — heartbeat; $3 — метка.
mir_tunnel_sleep_sec() {
  _total=$1
  _heartbeat=${2:-0}
  _label=${3:-}
  case "$_total" in
    ''|*[!0-9]*) return 1 ;;
  esac
  case "$_heartbeat" in
    ''|*[!0-9]*) _heartbeat=0 ;;
  esac
  [ "$_total" -le 0 ] && return 0
  if [ "$_heartbeat" -eq 0 ]; then
    sleep "$_total"
    return 0
  fi
  _step=60
  _done=0
  _last_hb=0
  _start=$(mir_tunnel_now_epoch)
  while [ "$_done" -lt "$_total" ]; do
    _left=$((_total - _done))
    _s=$_step
    [ "$_left" -lt "$_s" ] && _s=$_left
    sleep "$_s"
    _done=$((_done + _s))
    if [ "$_heartbeat" -gt 0 ]; then
      _now=$(mir_tunnel_now_epoch)
      if [ -n "$_now" ] && [ -n "$_start" ]; then
        if [ "$_last_hb" -eq 0 ] || [ $((_now - _last_hb)) -ge "$_heartbeat" ]; then
          _remain=$(( (_total - _done) / 60 ))
          [ "$_remain" -lt 0 ] && _remain=0
          if [ -n "$_label" ]; then
            log_lib "[bg_refresh] $_label: осталось ~${_remain} мин"
          else
            log_lib "[bg_wait] осталось ~${_remain} мин"
          fi
          _last_hb=$_now
        fi
      elif [ $((_done - _last_hb)) -ge "$_heartbeat" ]; then
        _remain=$(( (_total - _done) / 60 ))
        [ "$_remain" -lt 0 ] && _remain=0
        log_lib "[bg_wait] осталось ~${_remain} мин"
        _last_hb=$_done
      fi
    fi
  done
}

log_lib() {
  _line="[$(date '+%Y-%m-%d %H:%M:%S')] $*"
  echo "$_line" >>"$LOG"
  mir_tunnel_android_log "$_line" || true
  # Копия в файл при запуске из action_menu (Magisk не даёт PTY — в «консоль» echo не попадёт).
  [ -n "${MIR_TUNNEL_LOG_TEE:-}" ] && echo "$_line" >>"${MIR_TUNNEL_LOG_TEE}" 2>/dev/null || true
  # Вкладка «Логи» Magisk (magisk.log) — не путать с logcat.
  if [ "${MIR_TUNNEL_LOG_MAGISK:-0}" = 1 ]; then
    mir_tunnel_append_magisk_log "[mir-tunnel] $_line"
  fi
  # Вывод в stdout: часть сборок Magisk показывает ход «Действия» только из stdout.
  if [ "${MIR_TUNNEL_LOG_STDOUT:-0}" = 1 ]; then
    echo "$_line"
  fi
  # Интерактивный терминал (adb, Termux) или MIR_TUNNEL_LOG_CONSOLE=1 в mir_tunnel_env.sh
  if [ "${MIR_TUNNEL_LOG_CONSOLE:-0}" = 1 ] || [ -t 2 ] 2>/dev/null || [ -t 1 ] 2>/dev/null; then
    echo "$_line" >&2
  fi
}

_MIR_LAST_STATE=""
mir_tunnel_set_state() {
  _state="$1"
  [ "$_state" = "$_MIR_LAST_STATE" ] && return 0
  _MIR_LAST_STATE="$_state"
  _prop="$MODULE_PATH/module.prop"
  [ -f "$_prop" ] || return 0
  _tmp="${_prop}.tmp.$$"
  _escaped=$(printf '%s' "$_state" | sed 's/[\/&]/\\&/g')
  sed "s/^description=.*/description=$_escaped/" "$_prop" >"$_tmp" && mv "$_tmp" "$_prop"
}

# Уведомление пользователю: шторка (Android cmd notification) + logcat + user_status.log.
# Стиль messaging — в шторке у сообщения видно время (как message); текст: дата/время + суть.
# Fallback: bigtext с датой в заголовке.
notify_user() {
  nu_msg=$1
  [ -z "$nu_msg" ] && return
  _ust=$MODULE_PATH/user_status.log
  _ts=$(date '+%Y-%m-%d %H:%M:%S')
  echo "$_ts $nu_msg" >>"$_ust"
  mir_tunnel_android_log "mir-tunnel: $nu_msg" || true
  [ "${NOTIFY_ENABLE:-1}" != 1 ] && return
  command -v cmd >/dev/null 2>&1 || return
  # Use cached notification command
  _nu_esc=$(printf '%s' "$nu_msg" | sed 's/[\/&]/\\&/g')
  case "$_MIR_NOTIFY_CMD" in
    su2000)
      su 2000 -c "cmd notification post -S messaging --conversation \"WL Breaker\" --message \"$_nu_esc\" -t \"WL Breaker\" mir_tunnel \"$_nu_esc\"" && return 0
      ;;
    sushell)
      su shell -c "cmd notification post -S messaging --conversation \"WL Breaker\" --message \"$_nu_esc\" -t \"WL Breaker\" mir_tunnel \"$_nu_esc\"" && return 0
      ;;
    direct)
      cmd notification post -S messaging --conversation "WL Breaker" --message "$nu_msg" -t "WL Breaker" mir_tunnel "$nu_msg" && return 0
      ;;
  esac
  # Fallback bigtext
  case "$_MIR_NOTIFY_CMD" in
    su2000)
      su 2000 -c "cmd notification post -S bigtext -t \"WL Breaker · $_ts\" --bigText \"$_nu_esc\" mir_tunnel \"$_nu_esc\"" && return 0
      ;;
    sushell)
      su shell -c "cmd notification post -S bigtext -t \"WL Breaker · $_ts\" --bigText \"$_nu_esc\" mir_tunnel \"$_nu_esc\"" && return 0
      ;;
    direct)
      cmd notification post -S bigtext -t "WL Breaker · $_ts" --bigText "$nu_msg" mir_tunnel "$nu_msg" && return 0
      ;;
  esac
}

grace_stop() {
  pf=$1
  name=$2
  [ ! -f "$pf" ] && {
    log_lib "Остановка $name: pid-файл отсутствует ($pf), пропуск"
    return
  }
  pid=$(cat "$pf" 2>/dev/null)
  [ -z "$pid" ] && rm -f "$pf" && {
    log_lib "Остановка $name: pid в файле пуст, удаляю $pf"
    return
  }
  if kill -0 "$pid" 2>/dev/null; then
    log_lib "Останавливаю $name: SIGTERM pid=$pid (pid-файл $pf)…"
    kill -TERM "$pid" 2>/dev/null
    # Exponential backoff instead of fixed 1-second sleeps
    _delays="1 1 1 2 2 2 2 2 2 2"
    for _d in $_delays; do
      kill -0 "$pid" 2>/dev/null || break
      sleep "$_d"
    done
    if kill -0 "$pid" 2>/dev/null; then
      log_lib "Остановка $name: pid=$pid не завершился за 15s — отправляю SIGKILL"
      kill -KILL "$pid" 2>/dev/null
    fi
  else
    log_lib "Остановка $name: pid=$pid уже не существует — только удаляю pid-файл"
  fi
  rm -f "$pf"
  log_lib "Остановка $name: завершено, pid-файл удалён"
}

# [VK-TUNNEL DISABLED]
# mir_tunnel_vk_stop() {
#   grace_stop "$vktunnel_pid" "vk-tunnel"
#   rm -f "$vktunnel_pid"
# }

cycle_pid_file=$MODULE_PATH/cycle.pid
action_bg_pid_file=$MODULE_PATH/.action_bg.pid

# SIGTERM/KILL по дереву (cycle_action → proxy_parser_raw).
mir_tunnel_kill_pid_tree() {
  _root=$1
  _sig=${2:-TERM}
  [ -z "$_root" ] && return 0
  kill -0 "$_root" 2>/dev/null || return 0
  if command -v pgrep >/dev/null 2>&1; then
    for _c in $(pgrep -P "$_root" 2>/dev/null); do
      mir_tunnel_kill_pid_tree "$_c" "$_sig"
    done
  fi
  kill -"$_sig" "$_root" 2>/dev/null || true
}

# .action_bg.pid — subshell из action_menu; у cycle_action это getppid(), не чужой цикл.
mir_tunnel_action_bg_is_ours() {
  _bg=$(cat "$action_bg_pid_file" 2>/dev/null | tr -d '\r\n ')
  [ -z "$_bg" ] && return 1
  # setsid sh cycle_action.sh: action_bg = pid того же sh, что выполняет cycle_action.
  [ "$_bg" = "$$" ] && return 0
  _pp=$(getppid 2>/dev/null) || _pp=
  [ -n "$_pp" ] && [ "$_bg" = "$_pp" ]
}

mir_tunnel_cycle_is_running() {
  _old=$(cat "$cycle_pid_file" 2>/dev/null | tr -d '\r\n ')
  [ -n "$_old" ] && [ "$_old" != "$$" ] && kill -0 "$_old" 2>/dev/null && return 0
  _bg=$(cat "$action_bg_pid_file" 2>/dev/null | tr -d '\r\n ')
  if [ -n "$_bg" ] && kill -0 "$_bg" 2>/dev/null; then
    mir_tunnel_action_bg_is_ours || return 0
  fi
  if command -v pgrep >/dev/null 2>&1; then
    for _p in $(pgrep -f "${MODULE_PATH}/cycle_" 2>/dev/null); do
      [ "$_p" = "$$" ] && continue
      return 0
    done
  fi
  return 1
}

# Прервать фоновый cycle_action / probe (новое «Действие» или cycle_begin action).
mir_tunnel_abort_running_cycle() {
  _notify="${1:-1}"
  if ! mir_tunnel_cycle_is_running; then
    return 0
  fi
  log_lib "abort: прерываю предыдущий цикл (cycle.pid, action_bg; HTTP :8080 оставляем)"
  [ "$_notify" = 1 ] && notify_user "Прерываю предыдущее обновление…"
  mir_tunnel_parser_stop_orphans
  if command -v pgrep >/dev/null 2>&1; then
    for _p in $(pgrep -f "${MODULE_PATH}/cycle_refresh.sh" 2>/dev/null); do
      [ "$_p" = "$$" ] && continue
      mir_tunnel_kill_pid_tree "$_p" TERM
    done
  fi
  _bg=$(cat "$action_bg_pid_file" 2>/dev/null | tr -d '\r\n ')
  if [ -n "$_bg" ] && ! mir_tunnel_action_bg_is_ours; then
    mir_tunnel_kill_pid_tree "$_bg" TERM
  fi
  _old=$(cat "$cycle_pid_file" 2>/dev/null | tr -d '\r\n ')
  [ -n "$_old" ] && [ "$_old" != "$$" ] && mir_tunnel_kill_pid_tree "$_old" TERM
  if command -v pgrep >/dev/null 2>&1; then
    for _p in $(pgrep -f "${MODULE_PATH}/cycle_action.sh" 2>/dev/null); do
      [ "$_p" = "$$" ] && continue
      mir_tunnel_kill_pid_tree "$_p" TERM
    done
  fi
  sleep 2
  mir_tunnel_parser_stop_orphans
  if command -v pgrep >/dev/null 2>&1; then
    for _p in $(pgrep -f "${MODULE_PATH}/cycle_refresh.sh" 2>/dev/null); do
      [ "$_p" = "$$" ] && continue
      mir_tunnel_kill_pid_tree "$_p" KILL
    done
  fi
  _bg=$(cat "$action_bg_pid_file" 2>/dev/null | tr -d '\r\n ')
  if [ -n "$_bg" ] && ! mir_tunnel_action_bg_is_ours; then
    mir_tunnel_kill_pid_tree "$_bg" KILL
  fi
  _old=$(cat "$cycle_pid_file" 2>/dev/null | tr -d '\r\n ')
  [ -n "$_old" ] && [ "$_old" != "$$" ] && mir_tunnel_kill_pid_tree "$_old" KILL
  if command -v pgrep >/dev/null 2>&1; then
    for _p in $(pgrep -f "${MODULE_PATH}/cycle_action.sh" 2>/dev/null); do
      [ "$_p" = "$$" ] && continue
      mir_tunnel_kill_pid_tree "$_p" KILL
    done
  fi
  rm -f "$cycle_pid_file"
  mir_tunnel_action_bg_is_ours || rm -f "$action_bg_pid_file"
  log_lib "abort: предыдущий цикл остановлен"
}

# PIDs proxy_parser_raw этого модуля (демон, -once, system/bin/…): pgrep -f по пути ненадёжен на Android.
mir_tunnel_parser_pids() {
  _mod="${MODULE_PATH:-}"
  [ -n "$_mod" ] || return 0
  _pids=""
  _candidates=""
  if command -v pgrep >/dev/null 2>&1; then
    _candidates=$(pgrep -f proxy_parser_raw 2>/dev/null) || _candidates=""
  else
    _candidates=$(ps -A 2>/dev/null | awk '/proxy_parser_raw/{print $2}')
    [ -z "$_candidates" ] && _candidates=$(ps 2>/dev/null | awk '/proxy_parser_raw/{print $2}')
  fi
  for _p in $_candidates; do
    [ -z "$_p" ] || [ "$_p" = "$$" ] && continue
    _cmd=""
    if [ -r "/proc/$_p/cmdline" ]; then
      _cmd=$(tr '\0' ' ' <"/proc/$_p/cmdline" 2>/dev/null)
    fi
    [ -z "$_cmd" ] && continue
    case "$_cmd" in
      *"$_mod"*) _pids="$_pids $_p" ;;
    esac
  done
  _unique=""
  for _p in $_pids; do
    case " $_unique " in
      *" $_p "*) continue ;;
    esac
    _unique="$_unique $_p"
  done
  printf '%s' "$_unique"
}

# true если процесс — демон HTTP /sub (-listen), не -once.
mir_tunnel_parser_is_http_daemon_pid() {
  _p=$1
  [ -z "$_p" ] && return 1
  kill -0 "$_p" 2>/dev/null || return 1
  _cmd=""
  if [ -r "/proc/$_p/cmdline" ]; then
    _cmd=$(tr '\0' ' ' <"/proc/$_p/cmdline" 2>/dev/null)
  fi
  [ -z "$_cmd" ] && return 1
  case "$_cmd" in
    *"${MODULE_PATH}"*) ;;
    *) return 1 ;;
  esac
  case "$_cmd" in
    *-once*) return 1 ;;
  esac
  case "$_cmd" in
    *-listen*) return 0 ;;
  esac
  return 1
}

# PIDs демона proxy_parser_raw на PARSER_LISTEN (локальная /sub на :8080).
mir_tunnel_parser_http_daemon_pids() {
  _out=""
  for _p in $(mir_tunnel_parser_pids); do
    if mir_tunnel_parser_is_http_daemon_pid "$_p"; then
      _out="$_out $_p"
    fi
  done
  printf '%s' "$_out" | tr ' ' '\n' | sed '/^$/d' | sort -u | tr '\n' ' '
}

# Убить -once и прочие proxy_parser_raw, демон -listen :8080 не трогать.
mir_tunnel_parser_stop_orphans() {
  _mod="${MODULE_PATH:-}"
  _keep=$(mir_tunnel_parser_http_daemon_pids)
  _found=$(mir_tunnel_parser_pids)
  _kill=""
  for _p in $_found; do
    _skip=0
    for _k in $_keep; do
      [ "$_p" = "$_k" ] && _skip=1 && break
    done
    [ "$_skip" -eq 1 ] && continue
    _kill="$_kill $_p"
  done
  if [ -n "$_keep" ]; then
    _first=$(printf '%s\n' $_keep | sed '/^$/d' | head -n 1)
    if [ -n "$_first" ]; then
      echo "$_first" >"$MODULE_PATH/parser.pid"
      log_lib "parser: HTTP :8080 оставлен pid=$_first (локальная /sub)"
    fi
  else
    rm -f "$MODULE_PATH/parser.pid" 2>/dev/null
  fi
  if [ -z "$_kill" ]; then
    log_lib "parser: нет лишних proxy_parser_raw (HTTP-демон сохранён)"
    return 0
  fi
  log_lib "parser: SIGTERM лишние proxy_parser_raw:$_kill"
  for _p in $_kill; do
    mir_tunnel_kill_pid_tree "$_p" TERM
  done
  sleep 2
  _left=""
  for _p in $_kill; do
    kill -0 "$_p" 2>/dev/null && _left="$_left $_p"
  done
  if [ -n "$_left" ]; then
    log_lib "parser: SIGKILL лишние:$_left"
    for _p in $_left; do
      mir_tunnel_kill_pid_tree "$_p" KILL
    done
  fi
  return 0
}

# Остановить все proxy_parser_raw модуля (фоновый HTTP, -once, хвосты после cycle_refresh).
mir_tunnel_parser_stop_all() {
  _mod="${MODULE_PATH:-}"
  if [ -f "$MODULE_PATH/parser.pid" ]; then
    grace_stop "$MODULE_PATH/parser.pid" "proxy_parser"
  else
    rm -f "$MODULE_PATH/parser.pid" 2>/dev/null
  fi
  _found=$(mir_tunnel_parser_pids)
  if [ -z "$_found" ]; then
    log_lib "parser: нет процессов proxy_parser_raw для $_mod"
    return 0
  fi
  log_lib "parser: SIGTERM proxy_parser_raw: $_found"
  for _p in $_found; do
    mir_tunnel_kill_pid_tree "$_p" TERM
  done
  sleep 2
  _left=$(mir_tunnel_parser_pids)
  if [ -n "$_left" ]; then
    log_lib "parser: SIGKILL proxy_parser_raw: $_left"
    for _p in $_left; do
      mir_tunnel_kill_pid_tree "$_p" KILL
    done
    sleep 1
    _left=$(mir_tunnel_parser_pids)
  fi
  rm -f "$MODULE_PATH/parser.pid" 2>/dev/null
  if [ -n "$_left" ]; then
    log_lib "ERROR: parser: после stop остались pid=$_left (cmdline с $_mod)"
    return 1
  fi
  log_lib "parser: все proxy_parser_raw остановлены"
  return 0
}

# Фоновый cycle_refresh: sing-box модуля стоп; HTTP :8080 (/sub) не трогаем.
mir_tunnel_cycle_stop_workers_light() {
  mir_tunnel_parser_stop_orphans
  grace_stop "$singbox_pid" "sing-box"
  sleep 1
}

# Действие: sing-box модуля стоп; HTTP :8080 (/sub) и parser.pid демона — не трогаем.
# Идентичен _light (pack.sh проверяет наличие этой функции).
mir_tunnel_cycle_stop_workers_for_action() {
  mir_tunnel_cycle_stop_workers_light
}

# Полный сброс — Действие: sing-box и парсер остановить (VK-tunnel отключён).
mir_tunnel_cycle_stop_workers() {
  mir_tunnel_parser_stop_all
  grace_stop "$singbox_pid" "sing-box"
  sleep 1
}

mir_tunnel_cycle_end() {
  _cur=$(cat "$cycle_pid_file" 2>/dev/null | tr -d '\r\n ')
  [ "$_cur" = "$$" ] && rm -f "$cycle_pid_file"
}

# action — прервать предыдущий цикл и начать с нуля; refresh — пропустить, если цикл уже идёт.
# Возврат 0 = этот процесс владелец cycle.pid; 1 = refresh пропущен.
mir_tunnel_cycle_begin() {
  _role="${1:-refresh}"
  if [ "$_role" = "action" ]; then
    mir_tunnel_abort_running_cycle 0
    export MIR_TUNNEL_SKIP_STARTUP_REFRESH=1
  else
    unset MIR_TUNNEL_SKIP_STARTUP_REFRESH 2>/dev/null || true
    _old=$(cat "$cycle_pid_file" 2>/dev/null | tr -d '\r\n ')
    if [ -n "$_old" ] && [ "$_old" != "$$" ] && kill -0 "$_old" 2>/dev/null; then
      log_lib "cycle: уже выполняется pid=$_old — $_role пропущен (без параллельных запусков)"
      return 1
    fi
  fi
  if [ "$_role" = "action" ]; then
    mir_tunnel_cycle_stop_workers_for_action
  else
    mir_tunnel_cycle_stop_workers_light
  fi
  echo $$ >"$cycle_pid_file"
  log_lib "cycle: старт $_role pid=$$ (cycle.pid)"
  return 0
}

# LISTEN=host:port — ждём TCP LISTEN и живой pid (VK_LINK/PEER могут подключаться дольше первых секунд).
_wait_vk_listen() {
  _h="${LISTEN%:*}"
  _p="${LISTEN##*:}"
  if [ -z "$_h" ] || [ -z "$_p" ] || [ "$_h" = "$LISTEN" ]; then
    log_lib "VK tunnel: неверный LISTEN (нужен host:port): $LISTEN"
    notify_user "Ошибка: неверный LISTEN в parser_subscriptions.json"
    return 1
  fi
  _listen_max=${VK_LISTEN_WAIT_SEC:-35}
  case "$_listen_max" in ''|*[!0-9]*) _listen_max=35 ;; esac
  log_lib "VK tunnel: жду LISTEN ${_h}:${_p} (до ${_listen_max}s; nc и при необходимости /proc/net/tcp)…"
  sleep 1
  i=0
  while [ "$i" -lt "$_listen_max" ]; do
    _vp=$(cat "$vktunnel_pid" 2>/dev/null)
    if [ -n "$_vp" ] && ! kill -0 "$_vp" 2>/dev/null; then
      log_lib "ERROR: vk-tunnel завершился (pid $_vp), см. $vktunnel_log"
      notify_user "Ошибка: vk-tunnel завершился (см. vktunnel.log)"
      return 1
    fi
    if _socks_tcp_open "$_h" "$_p"; then
      log_lib "VK tunnel: LISTEN ${_h}:${_p} OK за ${i}s"
      notify_user "Этап: VK tunnel слушает $_h:$_p"
      return 0
    fi
    [ "$i" -eq 5 ] || [ "$i" -eq 15 ] || [ "$i" -eq 25 ] || [ "$i" -eq 32 ] && log_lib "VK tunnel: жду LISTEN ${_h}:${_p}… (${i}s / ${_listen_max}s)"
    sleep 1
    i=$((i + 1))
  done
  log_lib "ERROR: нет LISTEN на $LISTEN за ${_listen_max}s (PEER/VK_LINK, $vktunnel_log)"
  notify_user "Ошибка: VK tunnel не открыл порт $LISTEN (vktunnel.log)"
  return 1
}

# [VK-TUNNEL DISABLED]
# start_vk() {
#   if [ ! -x "$vktunnel_binary" ]; then
#     log_lib "VK tunnel: нет client (vk-turn-proxy): $vktunnel_binary"
#     notify_user "Ошибка: нет client (vk-tunnel) в модуле system/bin/"
#     return 1
#   fi
#   _retry_max=${VK_START_RETRY_MAX:-3}
#   case "$_retry_max" in ''|*[!0-9]*) _retry_max=3 ;; esac
#   if [ "$_retry_max" -gt 10 ] 2>/dev/null; then
#     log_lib "VK tunnel: VK_START_RETRY_MAX=$_retry_max слишком велик — ограничиваю 10"
#     _retry_max=10
#   fi
#   _pause=${VK_START_RETRY_SLEEP_SEC:-5}
#   case "$_pause" in ''|*[!0-9]*) _pause=5 ;; esac
#   _vkn=${#VK_LINK}
#   _attempt=0
#   while [ "$_attempt" -lt "$_retry_max" ]; do
#     _attempt=$((_attempt + 1))
#     if [ "$_attempt" -gt 1 ]; then
#       log_lib "VK tunnel: повтор старта $_attempt/$_retry_max (пауза ${_pause}s перед новым client)"
#       notify_user "VK tunnel: повтор запуска $_attempt/$_retry_max…"
#       mir_tunnel_vk_stop
#       sleep "$_pause"
#     fi
#     log_lib "VK tunnel: старт (попытка $_attempt/$_retry_max) $vktunnel_binary peer=$PEER listen=$LISTEN threads=$VLESS_THREADS log=$vktunnel_log (vk-link ${_vkn} симв.)"
#     mir_tunnel_set_state "vk starting"
#     "$vktunnel_binary" \
#       -peer "$PEER" \
#       -vk-link "$VK_LINK" \
#       -listen "$LISTEN" -vless -n "$VLESS_THREADS" \
#       >>"$vktunnel_log" 2>&1 &
#     echo $! >"$vktunnel_pid"
#     log_lib "VK tunnel: pid $(cat "$vktunnel_pid")"
#     if _wait_vk_listen; then
#       _vkc=${VK_TUNNEL_CAPTCHA_WAIT_SEC:-15}
#       case "$_vkc" in ''|*[!0-9]*) _vkc=15 ;; esac
#       if [ "$_vkc" -gt 0 ] 2>/dev/null; then
#         log_lib "VK tunnel: пауза ${_vkc}s после LISTEN (капча / вход в сессию)"
#         notify_user "VK tunnel: подождите ${_vkc} с (капча в браузере)…"
#         sleep "$_vkc"
#       fi
#       log_lib "VK tunnel: старт OK (попытка $_attempt/$_retry_max)"
#       mir_tunnel_set_state "vk ready"
#       return 0
#     fi
#     log_lib "VK tunnel: попытка $_attempt/$_retry_max не удалась (процесс завершился или нет LISTEN $LISTEN за ${VK_LISTEN_WAIT_SEC:-35}s), см. $vktunnel_log"
#     mir_tunnel_vk_stop
#   done
#   log_lib "ERROR: vk-tunnel не поднялся за $_retry_max попыток (LISTEN/капча/сессия)"
#   notify_user "Ошибка: vk-tunnel не запустился ($_retry_max попыток), см. vktunnel.log"
#   return 1
# }

start_sing() {
  if [ ! -x "$singbox_binary" ]; then
    log_lib "sing-box: нет бинарника: $singbox_binary"
    notify_user "Ошибка: нет sing-box в модуле system/bin/"
    return 1
  fi
  if [ ! -f "$config_json" ]; then
    log_lib "sing-box: нет $config_json"
    notify_user "Ошибка: нет config.json в каталоге модуля"
    return 1
  fi
  log_lib "sing-box: runtime-конфиг (iface / обход tun)…"
  mir_tunnel_prepare_singbox_runtime_config
  _singcf="$config_json"
  [ -f "$MODULE_PATH/config.runtime.json" ] && _singcf="$MODULE_PATH/config.runtime.json"
  _ifroute=$(cat "$(mir_tunnel_outbound_iface_file)" 2>/dev/null | tr -d '\r\n')
  [ -n "$_ifroute" ] || _ifroute="— (как в config.json)"
  log_lib "sing-box: старт SOCKS $SOCKS_HOST:$SOCKS_PORT → vk $LISTEN | $_singcf | iface $_ifroute"
  mir_tunnel_set_state "sing-box starting"
  "$singbox_binary" run -c "$_singcf" >>"$singbox_log" 2>&1 &
  echo $! >"$singbox_pid"
  log_lib "sing-box: pid $(cat "$singbox_pid")"
  notify_user "Этап: sing-box запущен"
}

# [VK-TUNNEL DISABLED]
# ensure_vk() {
#   _vh="${LISTEN%:*}"
#   _vp="${LISTEN##*:}"
#   log_lib "VK tunnel: ensure pid-файл=$vktunnel_pid LISTEN=$LISTEN"
#   if [ -f "$vktunnel_pid" ]; then
#     pid=$(cat "$vktunnel_pid" 2>/dev/null)
#     if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
#       if _socks_tcp_open "$_vh" "$_vp"; then
#         log_lib "VK tunnel: уже работает pid=$pid, LISTEN доступен"
#         return 0
#       fi
#       log_lib "VK tunnel: pid=$pid жив, но порт $LISTEN не слушает — перезапуск"
#       notify_user "VK tunnel: процесс есть, порта нет — перезапуск…"
#       mir_tunnel_vk_stop
#       sleep 1
#     else
#       log_lib "VK tunnel: pid=$pid не жив — новый старт"
#       rm -f "$vktunnel_pid"
#     fi
#   fi
#   start_vk
# }

ensure_sing() {
  log_lib "sing-box: ensure pid-файл=$singbox_pid"
  if [ -f "$singbox_pid" ]; then
    pid=$(cat "$singbox_pid" 2>/dev/null)
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      log_lib "sing-box: уже работает pid=$pid (без перезапуска; iface — cycle_action)"
      return 0
    fi
    log_lib "sing-box: pid не жив — новый старт"
    rm -f "$singbox_pid"
  fi
  start_sing
}

# true если vk-tunnel доступен для SOCKS-цепочки: не отключён явно и есть бинарник модуля system/bin/client.
# VK-tunnel в коде отключён ([VK-TUNNEL DISABLED]) — по умолчанию false, и цикл при отсутствии VPN
# идёт сразу в clearnet (turbopages/textproxy на физическом iface) вместо нерабочей SOCKS-цепочки.
mir_tunnel_vk_tunnel_available() {
  if [ "${MIR_TUNNEL_MODE_SUB_VK_DISABLED:-1}" != 0 ]; then
    log_lib "vk-tunnel: отключён в этой сборке (MIR_TUNNEL_MODE_SUB_VK_DISABLED=1) — SOCKS/VK-цепочка не используется"
    return 1
  fi
  # Бинарник vk-tunnel — только модульный system/bin/client (на прошивке /system/bin/client — другой бинарник).
  if [ ! -x "$vktunnel_binary" ]; then
    log_lib "vk-tunnel: нет бинарника $vktunnel_binary — SOCKS/VK-цепочка недоступна"
    return 1
  fi
  return 0
}

# true если в /proc/net/{tcp,tcp6} есть сокет TCP_LISTEN (st=0A) с локальным портом pdec (десятичный).
# Fallback, когда nc -z на прошивке не работает — иначе ложный «vk не слушает» при живом процессе.
_mir_tcp_listen_proc() {
  _pdec=$1
  case "$_pdec" in ''|*[!0-9]*) return 1 ;; esac
  _ph=$(printf '%04X' "$_pdec" 2>/dev/null) || return 1
  _ph=$(printf '%s' "$_ph" | tr 'abcdef' 'ABCDEF')
  for _nf in /proc/net/tcp /proc/net/tcp6; do
    [ -r "$_nf" ] || continue
    awk -v ph="$_ph" '
      BEGIN { f = 0 }
      NR > 1 && $4 == "0A" {
        n = split($2, a, ":")
        lp = a[n]
        if (lp == ph) f = 1
      }
      END { exit(f ? 0 : 1) }
    ' "$_nf" 2>/dev/null && return 0
  done
  return 1
}

# Проверка, что на host:port что-то слушает (nc при возможности, иначе /proc).
_socks_tcp_open() {
  h=$1 p=$2
  # Use cached nc binary detection
  if [ -z "$_MIR_NC_BIN" ]; then
    _mir_detect_nc
  fi
  case "$_MIR_NC_BIN" in
    nc)
      nc -z "$h" "$p" 2>/dev/null && return 0
      ;;
    */nc)
      $_MIR_NC_BIN -z "$h" "$p" 2>/dev/null && return 0
      ;;
  esac
  if [ -x /system/bin/toybox ] && /system/bin/toybox nc -z "$h" "$p" 2>/dev/null; then return 0; fi
  if [ -x /data/adb/magisk/busybox ] && /data/adb/magisk/busybox nc -z -w2 "$h" "$p" 2>/dev/null; then return 0; fi
  case "$h" in
    127.0.0.1|0.0.0.0|""|localhost) _mir_tcp_listen_proc "$p" && return 0 ;;
  esac
  return 1
}

mir_tunnel_mode_sub() {
  [ "${MIR_TUNNEL_MODE_SUB:-1}" = 1 ]
}

mir_tunnel_mode_conf_file() {
  [ "${MIR_TUNNEL_MODE_CONF_FILE:-1}" = 1 ]
}

mir_tunnel_mode_conf_file_only() {
  mir_tunnel_mode_conf_file && ! mir_tunnel_mode_sub
}

# Перед -once: движок из меню/файла; при proxy0 UP — меньше параллельных sing-box (как в фоне без гонки с Box).
mir_tunnel_probe_env_for_once() {
  if [ -z "${MIR_TUNNEL_PROBE_ENGINE:-}" ] && [ -f "$MIR_TUNNEL_PROBE_ENGINE_STATE" ]; then
    MIR_TUNNEL_PROBE_ENGINE=$(tr -d '\r\n' <"$MIR_TUNNEL_PROBE_ENGINE_STATE" 2>/dev/null)
    export MIR_TUNNEL_PROBE_ENGINE
  fi
  if mir_tunnel_has_subscription_tun; then
    log_lib "parser -once: proxy0 UP — подписки через VPN; probe clearnet (bind .outbound_iface)"
  fi
  if [ -n "${MIR_TUNNEL_PROBE_ENGINE:-}" ]; then
    log_lib "parser -once: probe_engine=$MIR_TUNNEL_PROBE_ENGINE (env/меню)"
  else
    log_lib "parser -once: probe_engine=из parser_subscriptions.json"
  fi
}

# conf_file без HTTP: один проход fetch+probe+запись Box (-once).
mir_tunnel_parser_once_refresh() {
  _pbin="${PARSER_BINARY:-/system/bin/proxy_parser_raw}"
  if [ ! -x "$_pbin" ]; then
    log_lib "parser -once: нет $_pbin"
    return 1
  fi
  log_lib "parser -once: conf_file (без /sub HTTP)…"
  mir_tunnel_probe_env_for_once
  export MIR_TUNNEL_MODULE_DIR="$MODULE_PATH"
  export TMPDIR="${TMPDIR:-/data/local/tmp}"
  mir_tunnel_set_state "refresh starting"
  notify_user "Обновление Box config (без веб-подписки)…"
  if "$_pbin" -module "$MODULE_PATH" -once >>"$MODULE_PATH/parser.log" 2>&1; then
    _sum=$(grep -E "once done:|refresh ok:" "$MODULE_PATH/parser.log" 2>/dev/null | tail -1)
    [ -n "$_sum" ] && log_lib "parser -once: $_sum"
    if echo "$_sum" | grep -q "passed=0/"; then
      log_lib "parser -once: ОШИБКА — 0 узлов прошли probe (Box не перезаписан)"
      notify_user "0 рабочих узлов после проверки — Box не обновлён"
      return 1
    fi
    log_lib "parser -once: OK"
    mir_tunnel_set_state "refresh done"
    return 0
  fi
  log_lib "parser -once: ошибка (см. parser.log)"
  return 1
}

# Ждём TCP LISTEN proxy_parser_raw. PARSER_LISTEN=0.0.0.0:8080 → проверка 127.0.0.1:8080.
mir_tunnel_wait_parser_listen() {
  _pl=${PARSER_LISTEN:-127.0.0.1:8080}
  _ph="${_pl%:*}"
  _pp="${_pl##*:}"
  if [ -z "$_pp" ] || [ "$_pp" = "$_pl" ]; then
    log_lib "parser wait: неверный PARSER_LISTEN=$_pl"
    return 1
  fi
  case "$_ph" in
    127.0.0.1|localhost) _chk_h=127.0.0.1 ;;
    0.0.0.0|"") _chk_h=127.0.0.1 ;;
    *) _chk_h="$_ph" ;;
  esac
  _max=${PARSER_LISTEN_WAIT_SEC:-30}
  log_lib "parser: жду LISTEN ${_chk_h}:${_pp} (PARSER_LISTEN=$_pl, до ${_max}s)…"
  sleep 1
  i=0
  while [ "$i" -lt "$_max" ]; do
    if _socks_tcp_open "$_chk_h" "$_pp"; then
      log_lib "parser: LISTEN ${_chk_h}:${_pp} OK за ${i}s"
      return 0
    fi
    if [ -f "$MODULE_PATH/parser.pid" ]; then
      _ppp=$(cat "$MODULE_PATH/parser.pid" 2>/dev/null)
      if [ -n "$_ppp" ] && ! kill -0 "$_ppp" 2>/dev/null; then
        log_lib "ERROR: parser pid=$_ppp завершился за ${i}s — см. $MODULE_PATH/parser.log"
        notify_user "Ошибка: parser упал при старте (parser.log)"
        return 1
      fi
    fi
    [ "$i" -eq 5 ] || [ "$i" -eq 15 ] || [ "$i" -eq 25 ] && log_lib "parser: жду LISTEN ${_chk_h}:${_pp}… (${i}s / ${_max}s)"
    sleep 1
    i=$((i + 1))
  done
  log_lib "ERROR: parser нет LISTEN ${_chk_h}:${_pp} за ${_max}s (parser.log)"
  notify_user "Ошибка: парсер не открыл порт (parser.log)"
  return 1
}

# Локальный Go HTTP до vk-tunnel: тот же запуск, что в service.sh (-module -listen), затем ожидание порта.
mir_tunnel_ensure_parser() {
  if mir_tunnel_mode_conf_file_only; then
    log_lib "ensure_parser: enabled_modes=conf_file — HTTP /sub не поднимаем"
    return 0
  fi
  _pbin="${PARSER_BINARY:-/system/bin/proxy_parser_raw}"
  if [ ! -x "$_pbin" ]; then
    log_lib "ensure_parser: нет исполняемого $_pbin"
    return 1
  fi
  _http=$(mir_tunnel_parser_http_daemon_pids)
  if [ -n "$_http" ]; then
    _ppid=$(printf '%s\n' $_http | sed '/^$/d' | head -n 1)
    echo "$_ppid" >"$MODULE_PATH/parser.pid"
    log_lib "ensure_parser: HTTP :8080 уже слушает pid=$_ppid (оставляем /sub)"
    mir_tunnel_wait_parser_listen
    mir_tunnel_set_state "parser ready"
    return 0
  fi
  if [ -f "$MODULE_PATH/parser.pid" ]; then
    _ppid=$(cat "$MODULE_PATH/parser.pid" 2>/dev/null)
    if [ -n "$_ppid" ] && kill -0 "$_ppid" 2>/dev/null; then
      log_lib "ensure_parser: процесс уже есть pid=$_ppid"
    else
      log_lib "ensure_parser: старый pid мёртв — удаляю parser.pid"
      rm -f "$MODULE_PATH/parser.pid"
    fi
  fi
  if [ ! -f "$MODULE_PATH/parser.pid" ]; then
    log_lib "ensure_parser: старт $_pbin -module $MODULE_PATH -listen $PARSER_LISTEN"
    mir_tunnel_set_state "parser starting"
    export MIR_TUNNEL_SKIP_STARTUP_REFRESH=1
    "$_pbin" -module "$MODULE_PATH" -listen "$PARSER_LISTEN" >>"$MODULE_PATH/parser.log" 2>&1 &
    echo $! >"$MODULE_PATH/parser.pid"
    log_lib "ensure_parser: pid $(cat "$MODULE_PATH/parser.pid")"
  fi
  if mir_tunnel_wait_parser_listen; then
    mir_tunnel_set_state "parser ready"
    return 0
  fi
  return 1
}

_resolve_curl() {
  _c=$(command -v curl 2>/dev/null) && [ -n "$_c" ] && [ -x "$_c" ] && {
    echo "$_c"
    return 0
  }
  for _try in /system/bin/curl /vendor/bin/curl \
              /data/adb/magisk/curl /data/adb/ksu/bin/curl; do
    [ -x "$_try" ] && {
      echo "$_try"
      return 0
    }
  done
  return 1
}

# Файл с именем iface для proxy_parser_raw (прямой HTTP без SOCKS) и для логов.
mir_tunnel_outbound_iface_file() {
  printf '%s\n' "${MODULE_PATH}/.outbound_iface"
}

# Cache for notification method
_MIR_NOTIFY_CMD=""
mir_tunnel_detect_notify_cmd() {
  if su 2000 -c "cmd notification post --help" >/dev/null 2>&1; then
    _MIR_NOTIFY_CMD="su2000"
  elif su shell -c "cmd notification post --help" >/dev/null 2>&1; then
    _MIR_NOTIFY_CMD="sushell"
  else
    _MIR_NOTIFY_CMD="direct"
  fi
}
# Detect once at load
mir_tunnel_detect_notify_cmd

# Cache for nc binary
_MIR_NC_BIN=""
_mir_detect_nc() {
  if command -v nc >/dev/null 2>&1; then
    _MIR_NC_BIN="nc"
  elif [ -x /system/bin/toybox ]; then
    _MIR_NC_BIN="/system/bin/toybox nc"
  elif [ -x /data/adb/magisk/busybox ]; then
    _MIR_NC_BIN="/data/adb/magisk/busybox nc"
  else
    _MIR_NC_BIN=""
  fi
}
_mir_detect_nc

# true если IPv4 не loopback и не link-local.
mir_tunnel_is_usable_ipv4() {
  _ip=$1
  case "$_ip" in
    127.*|169.254.*|0.0.0.0|'') return 1 ;;
  esac
  return 0
}

# true если имя похоже на Wi‑Fi (префикс из env, по умолчанию wlan).
mir_tunnel_iface_is_wifi() {
  _if=$1
  _p=${MIR_TUNNEL_WIFI_PREFIX:-wlan}
  case "$_if" in
    "${_p}"*) return 0 ;;
    *) return 1 ;;
  esac
}

# Выбор iface: CURL_BIND_INTERFACE; иначе ip -4 — исключить lo/tun/…; приоритет Wi‑Fi с usable IPv4, иначе сотовый, иначе любой.
mir_tunnel_pick_outbound_iface() {
  if [ -n "${CURL_BIND_INTERFACE:-}" ]; then
    printf '%s\n' "$CURL_BIND_INTERFACE"
    return 0
  fi
  _pickwlan=""
  _pickcell=""
  _pickany=""
  while read -r _nif _if _inet _iprest _rest; do
    [ "$_inet" = inet ] || continue
    _ip=${_iprest%%/*}
    mir_tunnel_is_usable_ipv4 "$_ip" || continue
    case "$_if" in
      lo|tun*|dummy*|ifb*|sit*|gre*|erspan*|gretap*|ip6tnl*|docker*|veth*|wg*|zt*) continue ;;
    esac
    if mir_tunnel_iface_is_wifi "$_if"; then
      [ -z "$_pickwlan" ] && _pickwlan=$_if
      continue
    fi
    case "$_if" in
      rmnet*|ccmni*|ccemni*|pdp*|wwan*) [ -z "$_pickcell" ] && _pickcell=$_if ;;
      *) [ -z "$_pickany" ] && _pickany=$_if ;;
    esac
  done <<EOF
$(ip -4 -o addr show 2>/dev/null)
EOF
  if [ -n "$_pickwlan" ]; then
    printf '%s\n' "$_pickwlan"
    return 0
  fi
  if [ -n "$_pickcell" ]; then
    printf '%s\n' "$_pickcell"
    return 0
  fi
  if [ -n "$_pickany" ]; then
    printf '%s\n' "$_pickany"
    return 0
  fi
  return 1
}

# Записать выбранный iface в .outbound_iface (для Go) и залогировать.
# Создать /etc/resolv.conf с DNS оператора, если отсутствует.
# Go-резолвер (pure Go, без CGO) требует /etc/resolv.conf для DNS;
# на Android его нет — DNS через netd, но Go не умеет с ним работать.
mir_tunnel_ensure_resolv_conf() {
  [ -f /etc/resolv.conf ] && grep -q '^nameserver' /etc/resolv.conf 2>/dev/null && return 0
  # Извлечь DNS из dumpsys connectivity (DnsAddresses: [ /10.x.x.x, /10.y.y.y ])
  _dns_list=""
  if command -v dumpsys >/dev/null 2>&1; then
    _dns_list=$(dumpsys connectivity 2>/dev/null | grep -oE 'DnsAddresses: \[ [^]]+\]' | head -1 | sed 's/.*\[ //;s/ \].*//;s/,/ /g;s|/||g')
  fi
  if [ -z "$_dns_list" ] && command -v getprop >/dev/null 2>&1; then
    # fallback: system properties (старые Android)
    for _p in net.dns1 net.dns2; do
      _v=$(getprop "$_p" 2>/dev/null)
      [ -n "$_v" ] && _dns_list="$_dns_list $_v"
    done
    _dns_list=$(echo "$_dns_list" | sed 's/^[ ]*//')
  fi
  if [ -z "$_dns_list" ]; then
    log_lib "resolv.conf: не удалось найти DNS оператора (dumpsys/getprop) — пропуск"
    return 1
  fi
  # Записать .carrier_dns для Go-бинарника (readCarrierDNS в fetch.go)
  {
    echo "# Auto-generated by mir-tunnel (DNS from carrier)"
    for _ns in $_dns_list; do
      echo "$_ns"
    done
  } >"$MODULE_PATH/.carrier_dns"
  log_lib "resolv.conf: DNS оператора: $_dns_list → .carrier_dns"
  # Попытка создать /etc/resolv.conf ( может не работать на read-only /system)
  _tmp=/data/local/tmp/resolv.conf
  {
    echo "# Auto-generated by mir-tunnel (DNS from carrier)"
    for _ns in $_dns_list; do
      echo "nameserver $_ns"
    done
  } >"$_tmp"
  cp "$_tmp" /etc/resolv.conf 2>/dev/null && rm -f "$_tmp"
  if [ -f /etc/resolv.conf ] && grep -q '^nameserver' /etc/resolv.conf 2>/dev/null; then
    log_lib "resolv.conf: создан /etc/resolv.conf + .carrier_dns: $_dns_list"
    return 0
  fi
  rm -f "$_tmp" 2>/dev/null
  log_lib "resolv.conf: /etc/resolv.conf rdonly — используется только .carrier_dns ($_dns_list)"
  return 0
}

mir_tunnel_sync_outbound_iface() {
  mir_tunnel_ensure_resolv_conf
  _f=$(mir_tunnel_outbound_iface_file)
  if [ -n "${CURL_BIND_INTERFACE:-}" ]; then
    printf '%s\n' "$CURL_BIND_INTERFACE" >"$_f"
    log_lib "Исходящий интерфейс: $CURL_BIND_INTERFACE (принудительно CURL_BIND_INTERFACE) → .outbound_iface; sing-box route / curl / xray"
    return 0
  fi
  if _iface=$(mir_tunnel_pick_outbound_iface); then
    printf '%s\n' "$_iface" >"$_f"
    if mir_tunnel_iface_is_wifi "$_iface"; then
      _why="авто: Wi‑Fi (префикс ${MIR_TUNNEL_WIFI_PREFIX:-wlan}*, IPv4 не 169.254)"
    else
      case "$_iface" in
        rmnet*|ccmni*|ccemni*|pdp*|wwan*) _why="авто: мобильные данные" ;;
        *) _why="авто: первый подходящий iface с публичной/частной IPv4 (не lo/tun/…)" ;;
      esac
    fi
    log_lib "Исходящий интерфейс: $_iface ($_why) → .outbound_iface; sing-box route / curl / xray"
  else
    rm -f "$_f"
    log_lib "Исходящий интерфейс: не выбран (нет IPv4 на wlan/rmnet/…) — .outbound_iface удалён"
  fi
}

# UP proxy0/tun0 (Box/VPN) — парсер качает подписки plain HTTP (как curl, без --interface); VK/SOCKS если пусто.
# Те же правила, что listSubscriptionTunIfaces() в proxy_parser_raw.
mir_tunnel_net_iface_is_up() {
  _if=$1
  [ -n "$_if" ] || return 1
  if ip link show "$_if" 2>/dev/null | grep -qE ',UP,|,UP>|state UP'; then
    return 0
  fi
  _op=$(cat "/sys/class/net/${_if}/operstate" 2>/dev/null) || _op=
  case "$_op" in
    up|unknown) return 0 ;;
  esac
  return 1
}

mir_tunnel_subscription_tun_ifaces() {
  if [ "${MIR_TUNNEL_SUBSCRIPTION_TUN_FETCH:-1}" = 0 ]; then
    return 0
  fi
  for _if in proxy0 tun0; do
    if mir_tunnel_net_iface_is_up "$_if"; then
      printf '%s\n' "$_if"
    fi
  done
}

mir_tunnel_has_subscription_tun() {
  mir_tunnel_subscription_tun_ifaces | grep -q .
}

mir_tunnel_subscription_tun_label() {
  _s=""
  if [ "${MIR_TUNNEL_SUBSCRIPTION_TUN_FETCH:-1}" = 0 ]; then
    return 0
  fi
  for _if in proxy0 tun0; do
    if mir_tunnel_net_iface_is_up "$_if"; then
      [ -n "$_s" ] && _s="${_s}→"
      _s="${_s}${_if}"
    fi
  done
  printf '%s' "$_s"
}

# true если последний /refresh скачал хотя бы одну строку vless с URL подписок.
mir_tunnel_health_subscription_fetched() {
  _url="${PARSER_REFRESH_URL%/}/health"
  _json=""
  CURLBIN=""
  CURLBIN=$(_resolve_curl) || CURLBIN=""
  if [ -n "$CURLBIN" ]; then
    _json=$("$CURLBIN" -fsS -m 20 "$_url" 2>/dev/null) || true
  elif [ -x /data/adb/magisk/busybox ]; then
    _json=$(/data/adb/magisk/busybox wget -q -T 20 -O - "$_url" 2>/dev/null) || true
  fi
  [ -z "$_json" ] && return 1
  _n=$(printf '%s' "$_json" | tr -d '\n\r' | sed -n 's/.*"vless_from_subs"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p')
  case "$_n" in
    ''|*[!0-9]*) return 1 ;;
  esac
  [ "$_n" -gt 0 ]
}

# do_refresh без VK, если UP proxy0/tun0. return 0 — данные подписок есть; 1 — нужна цепочка VK.
mir_tunnel_try_refresh_via_tun() {
  if ! mir_tunnel_has_subscription_tun; then
    return 1
  fi
  _tun=$(mir_tunnel_subscription_tun_label)
  log_lib "подписки: UP ${_tun} — POST /refresh (plain HTTP как curl, без --interface)"
  notify_user "Подписки через VPN (${_tun}), без bind…"
  do_refresh && mir_tunnel_health_subscription_fetched
}

# sing-box: копия config.json с route.default_interface (и без auto_detect на VPN), чтобы SOCKS/цепочка не шла через tun0.
mir_tunnel_prepare_singbox_runtime_config() {
  _base="$MODULE_PATH/config.json"
  _out="$MODULE_PATH/config.runtime.json"
  log_lib "sing-box runtime: базовый конфиг $_base → при необходимости $_out"
  iface=$(cat "$(mir_tunnel_outbound_iface_file)" 2>/dev/null | tr -d '\r\n' | sed 's/[[:space:]]*$//')
  [ -z "$iface" ] && iface=$(mir_tunnel_pick_outbound_iface 2>/dev/null) || true
  if [ -z "$iface" ]; then
    rm -f "$_out"
    log_lib "sing-box runtime: нет iface — без $_out, только $_base"
    return 0
  fi
  export MIR_TUNNEL_SB_IFACE="$iface"
  log_lib "sing-box runtime: подставляю route.default_interface=$iface (override_android_vpn=false, auto_detect_interface=false)"
  if ! awk '
  BEGIN {
    iface = ENVIRON["MIR_TUNNEL_SB_IFACE"]
    gsub(/\\/, "\\\\", iface)
    gsub(/"/, "\\\"", iface)
  }
  /"auto_detect_interface"[[:space:]]*:[[:space:]]*true[[:space:]]*,/ {
    if (length(iface) > 0) {
      print "    \"override_android_vpn\": false,"
      print "    \"auto_detect_interface\": false,"
      print "    \"default_interface\": \"" iface "\","
      next
    }
  }
  { print }
  ' "$_base" >"$_out"; then
    unset MIR_TUNNEL_SB_IFACE
    rm -f "$_out"
    log_lib "ERROR: sing-box runtime awk failed, используем config.json"
    return 0
  fi
  unset MIR_TUNNEL_SB_IFACE
  log_lib "sing-box runtime: $_out default_interface=$iface"
}

# Доп. аргументы curl для исходящего в интернет (не для 127.0.0.1).
mir_tunnel_curl_bind_args() {
  _iface=$(cat "$(mir_tunnel_outbound_iface_file)" 2>/dev/null | tr -d '\r\n')
  [ -z "$_iface" ] && return 0
  printf '%s\n' "--interface=$_iface"
}

# POST без curl: локальный парсер на 127.0.0.1 (busybox nc).
_refresh_post_via_nc() {
  _full=$1
  _u=${_full#http://}
  _u=${_u#https://}
  _hp=${_u%%/*}
  _path=/${_u#*/}
  case "$_hp" in *:*) _h="${_hp%%:*}"; _p="${_hp##*:}" ;; *) _h="$_hp"; _p=80 ;; esac
  BB=/data/adb/magisk/busybox
  [ ! -x "$BB" ] && return 1
  _first=$(printf 'POST %s HTTP/1.1\r\nHost: %s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n' "$_path" "$_hp" | "$BB" nc -w 600 "$_h" "$_p" 2>/dev/null | head -n1)
  echo "$_first" | grep -qE 'HTTP/[0-9.]+ 2[0-9][0-9]'
}

# Файл .socks_probe_url — URL для GET /probe/socks (парсер читает при пустом query url=).
# По умолчанию HTTP gstatic.
mir_tunnel_write_socks_probe_url() {
  printf '%s\n' "${SOCKS_PROBE_URL:-http://connectivitycheck.gstatic.com/generate_204}" >"${MODULE_PATH}/.socks_probe_url" 2>/dev/null || true
}

# true если через SOCKS отвечает целевой URL (curl напрямую к SOCKS, без парсера на 8080).
_socks_internet_probe() {
  _curl=$1
  _url=$2
  _t=$3
  [ -z "$_curl" ] && return 1
  "$_curl" -fsS --max-time "$_t" --socks5-hostname "${SOCKS_HOST}:${SOCKS_PORT}" "$_url" >/dev/null 2>&1
}

# GET /probe/socks: внутри парсера — тот же HTTP через SOCKS/iface, что и загрузка subscription_urls.
_socks_probe_via_parser() {
  _url="${PARSER_REFRESH_URL%/}/probe/socks"
  CURLBIN=""
  CURLBIN=$(_resolve_curl) || CURLBIN=""
  if [ -n "$CURLBIN" ]; then
    "$CURLBIN" -fsS -m 65 "$_url" >/dev/null 2>&1 && return 0
    return 1
  fi
  if [ -x /data/adb/magisk/busybox ]; then
    /data/adb/magisk/busybox wget -q -T 65 -O /dev/null "$_url" 2>/dev/null && return 0
  fi
  return 1
}

# Фактическая проверка (не только TCP): (1) curl+socks5 на SOCKS_PROBE_URL, если есть curl;
# (2) иначе или после неудачи curl — GET /probe/socks (тот же стек, что загрузка подписок).
# SOCKS_SKIP_INTERNET_PROBE=1 — только TCP, без HTTP.
# SOCKS_NO_PARSER_PROBE=1 — не вызывать /probe/socks (остаётся только curl; без curl — fail).
# SOCKS_PROBE_RETRIES — попыток на каждый метод, пауза 2s (дефолт 5).
_socks_chain_internet_ok() {
  _probe=$1
  _pmax=$2
  if [ "${SOCKS_SKIP_INTERNET_PROBE:-0}" = 1 ]; then
    log_lib "SOCKS: SOCKS_SKIP_INTERNET_PROBE=1 — без HTTP-пробы (только TCP inbound)"
    return 0
  fi
  mir_tunnel_write_socks_probe_url
  _attempts=${SOCKS_PROBE_RETRIES:-5}
  CURLBIN=""
  CURLBIN=$(_resolve_curl) || CURLBIN=""

  if [ -n "$CURLBIN" ]; then
    _a=0
    while [ "$_a" -lt "$_attempts" ]; do
      if _socks_internet_probe "$CURLBIN" "$_probe" "$_pmax"; then
        log_lib "SOCKS: интернет OK — curl+socks5 → $_probe ($((_a + 1))/${_attempts})"
        return 0
      fi
      _a=$((_a + 1))
      [ "$_a" -lt "$_attempts" ] && sleep 2
    done
    log_lib "SOCKS: curl+socks5 не прошёл (${_attempts}×) → $_probe"
  else
    log_lib "SOCKS: curl не найден — проверка через GET /probe/socks (как подписки)"
  fi

  if [ "${SOCKS_NO_PARSER_PROBE:-0}" = 1 ]; then
    if [ -z "$CURLBIN" ]; then
      log_lib "SOCKS: SOCKS_NO_PARSER_PROBE=1 и нет curl — фактическую HTTP-пробу выполнить нельзя"
    else
      log_lib "SOCKS: SOCKS_NO_PARSER_PROBE=1 — без fallback GET /probe/socks"
    fi
    return 1
  fi

  _a=0
  while [ "$_a" -lt "$_attempts" ]; do
    if _socks_probe_via_parser; then
      if [ -n "$CURLBIN" ]; then
        log_lib "SOCKS: интернет OK — GET /probe/socks после неудачного curl"
      else
        log_lib "SOCKS: интернет OK — GET /probe/socks"
      fi
      return 0
    fi
    _a=$((_a + 1))
    [ "$_a" -lt "$_attempts" ] && sleep 2
  done
  log_lib "SOCKS: GET /probe/socks не прошёл (${_attempts}×) — цепочка SOCKS→VK→интернет не отвечает"
  return 1
}

# Ждём TCP на SOCKS, затем фактический HTTP (curl+socks5 и/или GET /probe/socks).
# При провале HTTP-пробы — перезапуск vk (и sing) до SOCKS_VK_RESTART_MAX.
wait_socks_port() {
  _probe="${SOCKS_PROBE_URL:-http://connectivitycheck.gstatic.com/generate_204}"
  _pmax="${SOCKS_PROBE_MAX_SEC:-25}"
  _vkmax="${SOCKS_VK_RESTART_MAX:-2}"
  _rsing="${SOCKS_FAIL_RESTART_SING:-1}"
  log_lib "SOCKS: жду ${SOCKS_HOST}:${SOCKS_PORT} до ${SOCKS_WAIT_SEC}s; warmup=${SOCKS_HTTP_WARMUP_SEC:-4}s; HTTP: curl+socks5 (${SOCKS_PROBE_RETRIES:-5}×) если есть; иначе/после сбоя — GET /probe/socks; NO_PARSER_PROBE=${SOCKS_NO_PARSER_PROBE:-0}; skip=${SOCKS_SKIP_INTERNET_PROBE:-0}; vk_restarts≤${_vkmax}"
  mir_tunnel_set_state "SOCKS checking"

  _restart_done=0
  while true; do
    i=0
    while [ "$i" -lt "$SOCKS_WAIT_SEC" ]; do
      if _socks_tcp_open "$SOCKS_HOST" "$SOCKS_PORT"; then
        log_lib "SOCKS: TCP ${SOCKS_HOST}:${SOCKS_PORT} слушает за ${i}s"
        break
      fi
      [ "$i" -eq 5 ] || [ "$i" -eq 10 ] || [ "$i" -eq 15 ] || [ "$i" -eq 20 ] && log_lib "SOCKS: жду порт ${SOCKS_HOST}:${SOCKS_PORT}… (${i}s / ${SOCKS_WAIT_SEC}s)"
      sleep 1
      i=$((i + 1))
    done
    if [ "$i" -ge "$SOCKS_WAIT_SEC" ]; then
      log_lib "ERROR: SOCKS TCP не поднялся за ${SOCKS_WAIT_SEC}s (${SOCKS_HOST}:${SOCKS_PORT})"
      notify_user "Ошибка: SOCKS не готов (порт), см. singbox.log / vktunnel.log"
      return 1
    fi

    _warm=${SOCKS_HTTP_WARMUP_SEC:-4}
    case "$_warm" in ''|*[!0-9]*) _warm=4 ;; esac
    if [ "$_warm" -gt 0 ] 2>/dev/null; then
      log_lib "SOCKS: пауза ${_warm}s после TCP LISTEN перед HTTP-пробой (разгон sing-box→VK, иначе часто 3× fail /probe/socks)"
      sleep "$_warm"
    fi

    if _socks_chain_internet_ok "$_probe" "$_pmax"; then
      mir_tunnel_set_state "SOCKS ready"
      notify_user "Этап: HTTP через цепочку SOCKS (VK→sing) проверен"
      return 0
    fi

    if [ "${SOCKS_RELAXED_ON_TCP:-0}" = 1 ]; then
      log_lib "SOCKS: SOCKS_RELAXED_ON_TCP=1 — HTTP-проба не прошла, порт SOCKS слушает; продолжаю"
      mir_tunnel_set_state "SOCKS ready"
      notify_user "SOCKS: без строгой пробы (RELAXED)"
      return 0
    fi

    log_lib "SOCKS: HTTP-проба не прошла (curl и/или GET /probe/socks); sing-box→vk"
    if [ "$_vkmax" -le 0 ] 2>/dev/null; then
      log_lib "ERROR: SOCKS_VK_RESTART_MAX=0 — не перезапускаю vk; SOCKS_SKIP_INTERNET_PROBE=1, SOCKS_RELAXED_ON_TCP=1, curl, или проверьте парсер LISTEN и GET /probe/socks"
      notify_user "Ошибка: SOCKS открыт, но пробы интернета не прошли (см. startup.log)"
      return 1
    fi
    if [ "$_restart_done" -ge "$_vkmax" ]; then
      log_lib "ERROR: после ${_vkmax} перезапуск(ов) vk/sing SOCKS всё ещё без интернета"
      notify_user "Ошибка: туннель не проходит проверку интернета (см. логи vk/sing)"
      return 1
    fi

    _try=$((_restart_done + 1))
    notify_user "Перезапуск vk-tunnel: нет интернета через SOCKS (восстановление $_try/$_vkmax)…"
    log_lib "SOCKS: перезапуск vk-tunnel (и при SOCKS_FAIL_RESTART_SING=$_rsing — sing-box), восстановление $_try/$_vkmax"
    # [VK-TUNNEL DISABLED] mir_tunnel_vk_stop + start_vk отключены; только sing-box restart при _rsing=1.
    # mir_tunnel_vk_stop
    # sleep 2
    # if ! start_vk; then
    #   log_lib "ERROR: start_vk после сбоя пробы не удался"
    #   notify_user "Ошибка: не удалось поднять vk-tunnel после перезапуска"
    #   return 1
    # fi
    if [ "$_rsing" = 1 ]; then
      grace_stop "$singbox_pid" "sing-box"
      sleep 1
      if ! start_sing; then
        log_lib "ERROR: start_sing после перезапуска vk не удался"
        notify_user "Ошибка: sing-box не запустился после перезапуска цепочки"
        return 1
      fi
    fi
    _restart_done=$((_restart_done + 1))
  done
}

# Сохраняет выбор движка проверки узлов (меню «Действия») для фонового cycle_refresh / service.
mir_tunnel_persist_probe_engine_choice() {
  _v=$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]' | tr -d '\r\n\t ')
  case "$_v" in
    xray|sing-box|singbox) ;;
    *) return 0 ;;
  esac
  [ "$_v" = "singbox" ] && _v=sing-box
  printf '%s\n' "$_v" >"$MIR_TUNNEL_PROBE_ENGINE_STATE" 2>/dev/null || return 1
  log_lib "probe_engine для фона: $_v → $MIR_TUNNEL_PROBE_ENGINE_STATE"
  return 0
}

do_refresh() {
  if mir_tunnel_mode_conf_file_only; then
    mir_tunnel_parser_once_refresh
    return $?
  fi
  # sync=1 — парсер выполняет refresh до конца до ответа (иначе sing-box гасится раньше времени).
  # Опционально MIR_TUNNEL_REFRESH_MODE=full|url — POST …/refresh?mode=… (в парсере: full = + speed test).
  # Обычно пусто: одна проверка узла (xray или sing-box) через ipinfo.io.
  _mode="${MIR_TUNNEL_REFRESH_MODE:-}"
  _ifile=$(mir_tunnel_outbound_iface_file)
  _iface=$(cat "$_ifile" 2>/dev/null | tr -d '\r\n')
  [ -n "$_iface" ] || _iface="(нет файла — парсер/xray без SO_BINDTODEVICE на прямом HTTP)"
  case "$_mode" in
    full) _mdesc="full (+ speed test cachefly)" ;;
    url) _mdesc="url (устар.; как пустой — ipinfo)" ;;
    *) _mdesc="ipinfo (по умолчанию)" ;;
  esac
  log_lib "Парсер /refresh: $_mdesc (mode=${_mode:-—}) iface=$_iface"
  mir_tunnel_set_state "refresh starting"
  notify_user "Этап: загрузка подписок и проверка узлов (может занять несколько минут)…"
  url="${PARSER_REFRESH_URL}/refresh?sync=1"
  if [ -n "$_mode" ]; then
    url="${url}&mode=${_mode}"
  fi
  # probe_engine: env MIR_TUNNEL_PROBE_ENGINE (выше по приоритету), иначе файл .probe_engine_choice после меню «Действия».
  _probe="${MIR_TUNNEL_PROBE_ENGINE:-}"
  if [ -z "$_probe" ] && [ -f "$MIR_TUNNEL_PROBE_ENGINE_STATE" ]; then
    _probe=$(tr -d '\r\n' <"$MIR_TUNNEL_PROBE_ENGINE_STATE" 2>/dev/null)
  fi
  _pl=""
  if [ -n "$_probe" ]; then
    _pl=$(printf '%s' "$_probe" | tr '[:upper:]' '[:lower:]' | tr -d '\r\n\t ')
    case "$_pl" in
      xray|sing-box|singbox) ;;
      *) _pl="" ;;
    esac
  fi
  if [ -n "$_pl" ]; then
    [ "$_pl" = "singbox" ] && _pl=sing-box
    url="${url}&probe_engine=${_pl}"
  fi
  log_lib "Парсер /refresh: POST $url"
  CURLBIN=""
  CURLBIN=$(_resolve_curl) || CURLBIN=""
  log_lib "Парсер /refresh: HTTP-клиент для POST — ${CURLBIN:-не найден (fallback wget/nc)}"
  if [ -n "$CURLBIN" ]; then
    if "$CURLBIN" -fsS -m 600 -X POST "$url" >/dev/null; then
      log_lib "Парсер /refresh: OK (curl), см. parser.log"
      mir_tunnel_set_state "refresh done"
      notify_user "Этап: подписки обновлены"
      return 0
    fi
    log_lib "ERROR: curl POST failed"
    notify_user "Ошибка: парсер не принял /refresh (curl)"
    return 1
  fi
  if [ -x /data/adb/magisk/busybox ]; then
    if /data/adb/magisk/busybox wget -q -O /dev/null --post-data="" "$url" 2>/dev/null; then
      log_lib "Парсер /refresh: OK (wget)"
      mir_tunnel_set_state "refresh done"
      notify_user "Этап: подписки обновлены"
      return 0
    fi
  fi
  if _refresh_post_via_nc "$url"; then
    log_lib "Парсер /refresh: OK (nc)"
    mir_tunnel_set_state "refresh done"
    notify_user "Этап: подписки обновлены"
    return 0
  fi
  log_lib "ERROR: no curl, wget POST failed, nc POST failed (install curl or check busybox nc)"
  notify_user "Ошибка: нет curl/wget для /refresh"
  return 1
}

# Разбор host:port clash_api (127.0.0.1:9090).
mir_tunnel_clash_api_host_port() {
  _addr="${1:-${CLASH_API_ADDR:-127.0.0.1:9090}}"
  _host="${_addr%:*}"
  _port="${_addr##*:}"
  case "$_port" in
    "$_addr") _host="127.0.0.1"; _port="9090" ;;
  esac
  printf '%s %s\n' "$_host" "$_port"
}

_mir_urlencode() {
  printf '%s' "$1" | sed \
    -e 's/%/%25/g' \
    -e 's/ /%20/g' \
    -e 's/:/%3A/g' \
    -e 's/\//%2F/g' \
    -e 's/?/%3F/g' \
    -e 's/&/%26/g' \
    -e 's/#/%23/g'
}

_mir_resolve_wget() {
  _c=$(command -v wget 2>/dev/null) && [ -n "$_c" ] && [ -x "$_c" ] && {
    echo "$_c"
    return 0
  }
  for _try in /data/adb/magisk/busybox /data/adb/ksu/bin/busybox; do
    [ -x "$_try" ] && "$_try" wget --help >/dev/null 2>&1 && {
      echo "$_try"
      return 0
    }
  done
  return 1
}

_mir_nc_run() {
  if [ -x /data/adb/magisk/busybox ]; then
    /data/adb/magisk/busybox nc "$@"
    return $?
  fi
  if command -v nc >/dev/null 2>&1; then
    nc "$@"
    return $?
  fi
  return 1
}

# GET clash_api: curl → busybox wget.
_mir_clash_http_get() {
  _url=$1
  _secret=$2
  _timeout=${3:-15}
  CURLBIN=""
  CURLBIN=$(_resolve_curl) || CURLBIN=""
  if [ -n "$CURLBIN" ]; then
    if [ -n "$_secret" ]; then
      "$CURLBIN" -fsS -m "$_timeout" -H "Authorization: Bearer $_secret" "$_url"
    else
      "$CURLBIN" -fsS -m "$_timeout" "$_url"
    fi
    return $?
  fi
  WGETBIN=""
  WGETBIN=$(_mir_resolve_wget) || return 1
  if [ "$WGETBIN" = "/data/adb/magisk/busybox" ] || [ "$WGETBIN" = "/data/adb/ksu/bin/busybox" ]; then
    if [ -n "$_secret" ]; then
      "$WGETBIN" wget -q -O - -T "$_timeout" --header "Authorization: Bearer $_secret" "$_url"
    else
      "$WGETBIN" wget -q -O - -T "$_timeout" "$_url"
    fi
    return $?
  fi
  if [ -n "$_secret" ]; then
    "$WGETBIN" -q -O - -T "$_timeout" --header "Authorization: Bearer $_secret" "$_url"
  else
    "$WGETBIN" -q -O - -T "$_timeout" "$_url"
  fi
}

# PUT JSON clash_api: curl → nc (busybox wget PUT не умеет).
_mir_clash_http_put_json() {
  _host=$1
  _port=$2
  _path=$3
  _secret=$4
  _body=$5
  _timeout=${6:-10}
  CURLBIN=""
  CURLBIN=$(_resolve_curl) || CURLBIN=""
  if [ -n "$CURLBIN" ]; then
    if [ -n "$_secret" ]; then
      "$CURLBIN" -fsS -m "$_timeout" -X PUT \
        "http://${_host}:${_port}${_path}" \
        -H "Authorization: Bearer $_secret" \
        -H "Content-Type: application/json" \
        --data "$_body" >/dev/null
    else
      "$CURLBIN" -fsS -m "$_timeout" -X PUT \
        "http://${_host}:${_port}${_path}" \
        -H "Content-Type: application/json" \
        --data "$_body" >/dev/null
    fi
    return $?
  fi
  _len=${#_body}
  _hdr="PUT ${_path} HTTP/1.1\r\nHost: ${_host}:${_port}\r\n"
  if [ -n "$_secret" ]; then
    _hdr="${_hdr}Authorization: Bearer ${_secret}\r\n"
  fi
  _hdr="${_hdr}Content-Type: application/json\r\nContent-Length: ${_len}\r\nConnection: close\r\n\r\n"
  _first=$(printf '%b%s' "$_hdr" "$_body" | _mir_nc_run -w "$_timeout" "$_host" "$_port" 2>/dev/null | head -n1)
  echo "$_first" | grep -qE 'HTTP/[0-9.]+ 2[0-9][0-9]'
}

# Из JSON delay-ответа clash_api — tag с минимальной задержкой (кроме direct).
_mir_clash_delay_best_tag() {
  sed 's/[{}]//g' | tr ',' '\n' | grep -v '"direct"' | sed 's/"//g; s/[[:space:]]//g' | awk -F: '
    NF >= 2 && $2 + 0 == $2 {
      v = $2 + 0
      if (best == "" || v < best) {
        best = v
        key = $1
      }
    }
    END { print key }
  '
}

_mir_clash_delay_for_tag() {
  _tag=$1
  _json=$2
  printf '%s' "$_json" | sed 's/[{}]//g' | tr ',' '\n' | sed 's/"//g; s/[[:space:]]//g' | awk -F: -v t="$_tag" '
    $1 == t { print $2; exit }
  '
}

# Текущий выбранный узел selector через GET /proxies/{group}.
_mir_clash_selector_now() {
  _host=$1
  _port=$2
  _group=$3
  _secret=$4
  _json=""
  _json=$(_mir_clash_http_get "http://${_host}:${_port}/proxies/${_group}" "$_secret" 8 2>/dev/null) || _json=""
  [ -z "$_json" ] && return 1
  printf '%s' "$_json" | tr -d '\n\r' | sed -n 's/.*"now"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1
}

# Балансировщик GLOBAL: GET /group/.../delay → PUT /proxies/GLOBAL с самым быстрым узлом.
mir_tunnel_balance_global() {
  if [ "${BALANCE_ENABLE:-1}" != 1 ]; then
    return 0
  fi
  if ! mir_tunnel_mode_conf_file; then
    return 0
  fi

  _group="${BALANCE_GROUP:-GLOBAL}"
  _secret="${CLASH_API_SECRET:-}"
  _probe="${BALANCE_PROBE_URL:-https://x.com}"
  _timeout="${BALANCE_PROBE_TIMEOUT_MS:-4000}"
  case "$_timeout" in
    ''|*[!0-9]*) _timeout=4000 ;;
  esac

  read -r _host _port <<EOF
$(mir_tunnel_clash_api_host_port "${CLASH_API_ADDR:-127.0.0.1:9090}")
EOF

  if ! _socks_tcp_open "$_host" "$_port"; then
    log_lib "balance: clash_api ${_host}:${_port} не слушает — пропуск"
    return 1
  fi

  if ! _resolve_curl >/dev/null 2>&1 && ! _mir_resolve_wget >/dev/null 2>&1; then
    log_lib "balance: нет curl/wget — пропуск"
    return 1
  fi

  _enc_probe=$(_mir_urlencode "$_probe")
  _delay_url="http://${_host}:${_port}/group/${_group}/delay?url=${_enc_probe}&timeout=${_timeout}"
  _delay_json=$(_mir_clash_http_get "$_delay_url" "$_secret" 45 2>/dev/null) || _delay_json=""
  if [ -z "$_delay_json" ]; then
    log_lib "balance: GET /group/${_group}/delay не удался"
    return 1
  fi

  _best=$(_mir_clash_delay_best_tag <<EOF
$_delay_json
EOF
)
  if [ -z "$_best" ]; then
    log_lib "balance: нет узлов кроме direct в delay-ответе"
    return 1
  fi

  _now=$(_mir_clash_selector_now "$_host" "$_port" "$_group" "$_secret") || _now=""
  if [ -n "$_now" ]; then
    _cur_delay=$(_mir_clash_delay_for_tag "$_now" "$_delay_json")
    if [ -n "$_cur_delay" ] && [ "$_cur_delay" -gt 0 ] 2>/dev/null; then
      log_lib "balance: ${_now} работает (delay=${_cur_delay}ms), не меняем"
      return 0
    fi
  fi

  if [ "$_now" = "$_best" ]; then
    log_lib "balance: ${_group} уже $_best — без смены"
    return 0
  fi

  _payload=$(printf '{"name":"%s"}' "$_best")
  if _mir_clash_http_put_json "$_host" "$_port" "/proxies/${_group}" "$_secret" "$_payload" 10; then
    log_lib "balance: ${_group} → $_best (было: ${_now:-?})"
    return 0
  fi
  log_lib "balance: PUT /proxies/${_group} name=$_best не удался"
  return 1
}
