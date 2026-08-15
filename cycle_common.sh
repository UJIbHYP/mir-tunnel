#!/system/bin/sh
# Общий цикл: parser → (VPN HTTP) → при отсутствии tun0/proxy0 VK→sing→SOCKS → /refresh.
# При UP proxy0/tun0 VK не поднимаем (даже если -once упал).
# Перед вызовом: export MODULE_PATH и source mir_tunnel_lib.sh.

mir_tunnel_cycle_refresh_core() {
  mir_tunnel_sync_outbound_iface

  mir_tunnel_ensure_parser || return 1

  if mir_tunnel_has_subscription_tun; then
    _tun=$(mir_tunnel_subscription_tun_label)
    log_lib "подписки: UP ${_tun} — refresh без VK (plain HTTP как curl)"
    mir_tunnel_set_state "refresh via VPN"
    notify_user "Подписки через VPN (${_tun}), без vk-tunnel…"
    if do_refresh; then
      if mir_tunnel_mode_conf_file_only; then
        _od=$(grep "once done:" "$MODULE_PATH/parser.log" 2>/dev/null | tail -1)
        case "$_od" in
          *passed=0/*)
            log_lib "подписки: VPN UP, probe 0 passed — Box не обновлён ($_od)"
            notify_user "Проверка: 0 рабочих узлов (см. parser.log)"
            return 1
            ;;
          *)
            log_lib "подписки: VPN + conf_file (-once) OK${_od:+ — $_od}"
            ;;
        esac
        return 0
      fi
      if mir_tunnel_health_subscription_fetched; then
        log_lib "подписки: VPN-маршрут OK (vless_from_subs > 0)"
        return 0
      fi
      log_lib "подписки: VPN UP, refresh OK но /health без vless_from_subs (HTTP-парсер?)"
      return 0
    fi
    log_lib "подписки: VPN UP (${_tun}), но parser -once/refresh не удался — VK не запускаем (см. parser.log)"
    notify_user "Ошибка обновления через VPN (vk-tunnel не нужен), см. parser.log"
    return 1
  fi

  log_lib "cycle: нет UP proxy0/tun0 — VK→sing-box→SOCKS перед refresh"
  mir_tunnel_set_state "refresh via VK"
  mir_tunnel_vk_stop
  grace_stop "$singbox_pid" "sing-box"
  sleep 1
  start_vk || return 1

  start_sing || {
    mir_tunnel_vk_stop
    return 1
  }

  wait_socks_port || {
    mir_tunnel_vk_stop
    grace_stop "$singbox_pid" "sing-box"
    return 1
  }

  do_refresh || {
    mir_tunnel_vk_stop
    grace_stop "$singbox_pid" "sing-box"
    return 1
  }

  grace_stop "$singbox_pid" "sing-box"
  if [ "${MIR_TUNNEL_VK_KEEP_AFTER_REFRESH:-0}" != 1 ]; then
    log_lib "cycle: данные получены — останавливаю vk-tunnel"
    mir_tunnel_vk_stop
  else
    log_lib "cycle: MIR_TUNNEL_VK_KEEP_AFTER_REFRESH=1 — vk-tunnel оставлен"
  fi
  return 0
}
