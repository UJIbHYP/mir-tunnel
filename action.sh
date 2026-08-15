#!/system/bin/sh
# Кнопка «Действие»: меню громкости (один раунд) → cycle / check / GitHub.
export MODULE_PATH="${MODDIR:-/data/adb/modules/mir-tunnel}"
command -v log >/dev/null 2>&1 && log -p i -t mir-tunnel "[action] start MODULE_PATH=$MODULE_PATH" 2>/dev/null || true
exec sh "$MODULE_PATH/action_menu.sh"
