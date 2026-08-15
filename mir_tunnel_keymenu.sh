# Выбор громкостью: ВНИЗ → 1, ВВЕРХ → 2, таймаут / ошибка → 0.
# Нужен export MODULE_PATH; source после mir_tunnel_lib.sh.

# Устройство с клавишами громкости (не первый event* — часто это тач/сенсоры).
mir_tunnel_find_vol_event() {
  for ev in /dev/input/event*; do
    [ -c "$ev" ] || continue
    if getevent -lp "$ev" 2>/dev/null | grep -qE 'KEY_VOLUMEUP|KEY_VOLUMEDOWN'; then
      echo "$ev"
      return 0
    fi
  done
  return 1
}

# Запасной вариант, если getevent -lp не видит клавиши (редкие прошивки).
mir_tunnel_guess_vol_event_from_proc() {
  awk '
    /^I:/ {
      if (nameok && ev != "") { print ev; exit }
      nameok = 0
      ev = ""
    }
    /^N: Name=/ {
      nameok = ($0 ~ /gpio-keys|mtk-kpd|mtk-pmic|mtk-pm8xxx|qpnp_pon|qpnp_resin|sunxi|0-keypad|pmic|pwrkey|pm8xxx|keypad|Volume|pmic_pwrkey|sprd-gpio/)
    }
    /^H: Handlers=/ {
      if (nameok && match($0, /event[0-9]+/))
        ev = "/dev/input/" substr($0, RSTART, RLENGTH)
    }
    END {
      if (nameok && ev != "") print ev
    }
  ' /proc/bus/input/devices 2>/dev/null | head -n1
}

mir_tunnel_vol_pick_12() {
  _sec=${1:-40}
  _f="${MODULE_PATH}/.mir_vol_choice"
  rm -f "$_f"
  _ev=$(mir_tunnel_find_vol_event)
  if [ -z "$_ev" ]; then
    _ev=$(mir_tunnel_guess_vol_event_from_proc)
  fi
  if [ -z "$_ev" ]; then
    for e in /dev/input/event2 /dev/input/event3 /dev/input/event4 /dev/input/event5 \
             /dev/input/event6 /dev/input/event1 /dev/input/event0; do
      [ -c "$e" ] && _ev=$e && break
    done
  fi
  if [ -z "$_ev" ]; then
    for e in /dev/input/event*; do
      [ -c "$e" ] && _ev=$e && break
    done
  fi
  if [ -z "$_ev" ]; then
    echo 0
    return 1
  fi
  [ -n "${MODULE_PATH:-}" ] && echo "$(date '+%Y-%m-%d %H:%M:%S') vol_pick device=$_ev" >>"${MODULE_PATH}/mir_tunnel_vol_event.log" 2>/dev/null

  TO=""
  if command -v timeout >/dev/null 2>&1; then
    TO="timeout $_sec"
  elif [ -x /data/adb/magisk/busybox ]; then
    TO="/data/adb/magisk/busybox timeout $_sec"
  fi

  # Только нажатие (DOWN / value 00000001). Иначе одно физ. нажатие даёт DOWN+UP — «два клика».
  if [ -n "$TO" ]; then
    $TO getevent -l "$_ev" 2>/dev/null | while read -r line; do
      echo "$line" | grep -qiE 'KEY_VOLUMEDOWN[[:space:]]+DOWN' && { echo 1 >"$_f"; killall getevent 2>/dev/null; exit 0; }
      echo "$line" | grep -qiE 'KEY_VOLUMEUP[[:space:]]+DOWN' && { echo 2 >"$_f"; killall getevent 2>/dev/null; exit 0; }
      echo "$line" | grep -qE '[[:space:]]0072[[:space:]]00000001' && { echo 1 >"$_f"; killall getevent 2>/dev/null; exit 0; }
      echo "$line" | grep -qE '[[:space:]]0073[[:space:]]00000001' && { echo 2 >"$_f"; killall getevent 2>/dev/null; exit 0; }
    done
  else
    getevent -l "$_ev" 2>/dev/null | while read -r line; do
      echo "$line" | grep -qiE 'KEY_VOLUMEDOWN[[:space:]]+DOWN' && { echo 1 >"$_f"; killall getevent 2>/dev/null; exit 0; }
      echo "$line" | grep -qiE 'KEY_VOLUMEUP[[:space:]]+DOWN' && { echo 2 >"$_f"; killall getevent 2>/dev/null; exit 0; }
      echo "$line" | grep -qE '[[:space:]]0072[[:space:]]00000001' && { echo 1 >"$_f"; killall getevent 2>/dev/null; exit 0; }
      echo "$line" | grep -qE '[[:space:]]0073[[:space:]]00000001' && { echo 2 >"$_f"; killall getevent 2>/dev/null; exit 0; }
    done &
    _gp=$!
    _w=0
    while [ "$_w" -lt "$_sec" ]; do
      [ -f "$_f" ] && break
      sleep 1
      _w=$((_w + 1))
    done
    kill "$_gp" 2>/dev/null
    killall getevent 2>/dev/null
  fi

  if [ -f "$_f" ]; then
    read -r V <"$_f"
    rm -f "$_f"
    echo "$V"
    return 0
  fi
  echo 0
  return 1
}
