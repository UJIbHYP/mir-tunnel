#!/system/bin/sh
# post-fs-data.sh – executed by Magisk after early init.
# Ensure executable bits for module scripts.
MODDIR="${MODDIR:-/data/adb/modules/mir-tunnel}"
chmod 755 "$MODDIR/service.sh" "$MODDIR/action.sh" "$MODDIR/post-fs-data.sh" "$MODDIR/action_menu.sh" "$MODDIR/cycle_refresh.sh" "$MODDIR/cycle_balance.sh" "$MODDIR/cycle_action.sh" "$MODDIR/cycle_common.sh" 2>/dev/null || true
# Log execution for debugging
echo "[post-fs-data] $(date) executed" >>"$MODDIR/post_fsf_debug.log"
# Launch the main service in background
setsid sh "$MODDIR/service.sh" >"$MODDIR/startup.log" 2>&1 &

