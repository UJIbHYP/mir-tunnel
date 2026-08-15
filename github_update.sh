#!/system/bin/sh
# Зависимости с GitHub (latest через API):
#   - https://github.com/SagerNet/sing-box — sing-box-*-android-arm64.tar.gz
#   - https://github.com/XTLS/Xray-core — Xray-android-arm64-v8a.zip
#   - https://github.com/cacggghp/vk-turn-proxy — client-android-arm64 (без расширения)
# Переопределение vk: UPDATE_URL_VK в mir_tunnel_env.sh.
export MODULE_PATH="${MODULE_PATH:-${MODDIR:-/data/adb/modules/mir-tunnel}}"
# shellcheck source=/dev/null
. "$MODULE_PATH/mir_tunnel_lib.sh"

BIN_DIR="$MODULE_PATH/system/bin"
TMP=/data/local/tmp/mir_tunnel_upd
mkdir -p "$BIN_DIR" "$TMP"

mir_tunnel_sync_outbound_iface

fetch_json() {
  _u=$1
  _out=$2
  _dom=${_u#*//}
  _dom=${_dom%%/*}
  _pp="$BIN_DIR/proxy_parser_raw"
  if [ -x "$_pp" ]; then
    log_lib "github_update: proxy_parser_raw GET host=$_dom → ${_out##*/} (HTTPS + iface, без SOCKS)"
    if "$_pp" -module "$MODULE_PATH" -http-get "$_u" -http-output "$_out" 2>>"$LOG"; then
      return 0
    fi
    log_lib "github_update: proxy_parser_raw -http-get не удался — пробую curl"
  else
    log_lib "github_update: нет $_pp — пробую curl"
  fi
  CURLBIN=$(_resolve_curl) || true
  if [ -n "$CURLBIN" ]; then
    _cb=$(mir_tunnel_curl_bind_args)
    if [ -n "$_cb" ]; then
      log_lib "github_update: curl GET host=$_dom → ${_out##*/} ($_cb)"
      "$CURLBIN" -fsSL --max-time 90 "$_cb" "$_u" -o "$_out" && return 0
    else
      log_lib "github_update: curl GET host=$_dom → ${_out##*/} (без --interface)"
      "$CURLBIN" -fsSL --max-time 90 "$_u" -o "$_out" && return 0
    fi
  fi
  log_lib "github_update: ОШИБКА fetch host=$_dom — нет рабочего proxy_parser_raw и curl"
  return 1
}

UNZ=unzip
command -v unzip >/dev/null 2>&1 || UNZ=/system/bin/unzip
[ ! -x "$UNZ" ] && UNZ=""

notify_user "GitHub: загрузка метаданных релизов…"
log_lib "========== github_update: старт (бинарники с GitHub) =========="
log_lib "[github_update] start — каталог бинарников $BIN_DIR tmp=$TMP"

# sing-box
J1="$TMP/sing-releases.json"
log_lib "github_update: этап sing-box — запрос API releases/latest"
if fetch_json "https://api.github.com/repos/SagerNet/sing-box/releases/latest" "$J1"; then
  SB_URL=$(grep -o 'https://github.com[^"]*' "$J1" | grep -E 'sing-box-.*-android-arm64\.tar\.gz' | head -n1)
  if [ -n "$SB_URL" ]; then
    notify_user "GitHub: sing-box скачивание…"
    if fetch_json "$SB_URL" "$TMP/sing.tgz"; then
      rm -rf "$TMP/singx"
      mkdir -p "$TMP/singx"
      tar -xzf "$TMP/sing.tgz" -C "$TMP/singx" 2>/dev/null || true
      SB_BIN=$(find "$TMP/singx" -type f -name sing-box 2>/dev/null | head -n1)
      if [ -n "$SB_BIN" ] && [ -f "$SB_BIN" ]; then
        cp -f "$SB_BIN" "$BIN_DIR/sing-box"
        chmod 755 "$BIN_DIR/sing-box"
        log_lib "[github_update] sing-box ok"
        notify_user "GitHub: sing-box обновлён"
      else
        log_lib "[github_update] sing-box not found in tarball"
        notify_user "Ошибка: sing-box не найден в архиве"
      fi
    fi
  fi
else
  notify_user "Ошибка: API sing-box"
  log_lib "github_update: этап sing-box — не удалось скачать API JSON"
fi

# Xray
log_lib "github_update: этап xray — запрос API releases/latest"
J2="$TMP/xray-releases.json"
if fetch_json "https://api.github.com/repos/XTLS/Xray-core/releases/latest" "$J2"; then
  XR_URL=$(grep -o 'https://github.com[^"]*' "$J2" | grep -iE 'android.*arm64.*v8a.*\.zip' | head -n1)
  if [ -z "$XR_URL" ]; then
    XR_URL=$(grep -o 'https://github.com[^"]*' "$J2" | grep -iE 'android.*arm64.*\.zip' | head -n1)
  fi
  if [ -n "$XR_URL" ]; then
    notify_user "GitHub: xray скачивание…"
    if fetch_json "$XR_URL" "$TMP/xray.zip"; then
      rm -rf "$TMP/xrayd"
      mkdir -p "$TMP/xrayd"
      if [ -n "$UNZ" ] && [ -x "$UNZ" ]; then
        "$UNZ" -o -q "$TMP/xray.zip" -d "$TMP/xrayd" 2>/dev/null || true
      else
        busybox unzip -o -q "$TMP/xray.zip" -d "$TMP/xrayd" 2>/dev/null || true
      fi
      XB=$(find "$TMP/xrayd" -type f \( -name xray -o -name Xray \) 2>/dev/null | head -n1)
      if [ -n "$XB" ] && [ -f "$XB" ]; then
        cp -f "$XB" "$BIN_DIR/xray"
        chmod 755 "$BIN_DIR/xray"
        log_lib "[github_update] xray ok"
        notify_user "GitHub: xray обновлён"
      else
        log_lib "[github_update] xray not found in zip"
        notify_user "Ошибка: xray не найден в zip"
      fi
    fi
  fi
else
  notify_user "Ошибка: API xray"
  log_lib "github_update: этап xray — не удалось скачать API JSON"
fi

# vk-turn-proxy
log_lib "github_update: этап vk-client (cacggghp/vk-turn-proxy)"
J3="$TMP/vk-releases.json"
VK_URL=""
if [ -n "${UPDATE_URL_VK:-}" ]; then
  VK_URL=$UPDATE_URL_VK
  log_lib "[github_update] vk: using UPDATE_URL_VK override"
else
  if fetch_json "https://api.github.com/repos/cacggghp/vk-turn-proxy/releases/latest" "$J3"; then
    VK_URL=$(grep -o 'https://github.com/cacggghp/vk-turn-proxy/releases/download/[^"]*client-android-arm64' "$J3" | head -n1)
  fi
fi
if [ -n "$VK_URL" ]; then
  notify_user "GitHub: vk-client (vk-turn-proxy)…"
  if fetch_json "$VK_URL" "$TMP/vk.bin"; then
    cp -f "$TMP/vk.bin" "$BIN_DIR/client"
    chmod 755 "$BIN_DIR/client"
    log_lib "[github_update] vk client ok url=$VK_URL"
    notify_user "GitHub: client обновлён"
  else
    log_lib "[github_update] vk download failed"
    notify_user "Ошибка: скачивание vk-client"
  fi
else
  log_lib "[github_update] vk: no URL (API failed or no client-android-arm64 asset)"
  notify_user "Пропуск vk-client: нет ссылки (API / ассет)"
fi

rm -rf "$TMP"/*.json "$TMP"/*.tgz "$TMP"/*.zip "$TMP/vk.bin" "$TMP/singx" "$TMP/xrayd" 2>/dev/null
log_lib "[github_update] done — временные файлы очищены"
log_lib "========== github_update: конец =========="
notify_user "GitHub: готово (детали в startup.log)"
exit 0
