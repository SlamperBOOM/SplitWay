package main

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// Tray, notification and dialog strings (US3). The window's strings are in frontend/src/i18n.ts.
// i18n_test.go checks both tables have the same keys and no empty values.
var trEN = map[string]string{
	"share.subscription.qr": "Entire subscription — %s",
	"share.profile.qr":      "One profile — %s",
	"share.scan":            "Anyone scanning this code can use the entire subscription. Press Esc to close.",
	"share.scanProfile":     "This code shares one profile. Other servers may use the same credentials. Press Esc to close.",
	"state.Disconnected":    "Disconnected",
	"state.Connecting":      "Connecting…",
	"state.Connected":       "Connected",
	"state.Reconnecting":    "Reconnecting…",
	"state.Failed":          "Connection failed",

	"tray.serviceDown":     "Service not reachable",
	"tray.starting":        "Starting the VPN service…",
	"tray.startService":    "Start service",
	"tray.disconnect":      "Disconnect",
	"tray.cancelReconnect": "Stop reconnecting",
	"tray.connect":         "Connect %s",
	"tray.profiles":        "Profiles",
	"tray.update":          "Update available",
	"tray.open":            "Open",
	"tray.quit":            "Quit",
	"tray.failed":          "%s failed",
	"update.available":     "SplitWay %s is available",
	"update.ready":         "SplitWay %s is ready to install",

	"note.sample":           "Notification check",
	"note.sampleBody":       "SplitWay notifications work.",
	"note.connected":        "VPN connected",
	"note.connectedBody":    "Connection established.",
	"note.disconnected":     "VPN disconnected",
	"note.disconnectedBody": "Connection closed.",
	"note.lost":             "Connection lost",
	"note.reconnecting":     "Reconnecting…",
	"note.blocked":          " The kill switch is on: traffic is blocked until the VPN is back.",
	"note.restored":         "Connection restored",
	"note.restoredBody":     "The VPN is back.",
	"note.failed":           "Connection failed",
	"note.failedDefault":    "The VPN could not connect.",
	"note.failover":         "Switched to the backup profile",
	"note.failoverBody":     "Couldn’t connect to %s. Connecting to %s.",

	"dialog.chooseApp":      "Choose an application",
	"dialog.programs":       "Programs (*.exe)",
	"dialog.importRules":    "Import rules",
	"dialog.textFiles":      "Text files (*.txt)",
	"dialog.allFiles":       "All files",
	"dialog.backupFiles":    "Splitway backups (*.splitway-backup)",
	"dialog.openBackup":     "Open a backup",
	"dialog.importPolicy":   "Import a policy",
	"dialog.policyFiles":    "SplitWay policies (*.splitway-policy)",
	"dialog.policyTooLarge": "The policy file exceeds 4 MiB.",
	"dialog.policyInvalid":  "The policy file is not valid UTF-8 JSON.",

	// Session errors that reach a notification; other codes keep the service message.
	"err.AUTH_FAILED":         "The server rejected the login: check the key, user name or password.",
	"err.SERVER_UNREACHABLE":  "The server does not answer. Check the internet connection and the server address.",
	"err.ENGINE_START_FAILED": "The VPN engine could not start. Export the logs for details.",
	"err.POLICY_APPLY_FAILED": "The routing rules could not be applied. Export the logs for details.",
	"err.VERIFY_FAILED":       "The connection was set up, but traffic does not pass through it.",
	"err.INTERNAL":            "Internal service error. Export the logs for details.",
	"err.DRIVER_MISSING":      "The OpenVPN driver is missing. Repair the installation in Windows Settings > Apps > Splitway.",
}

var trRU = map[string]string{
	"share.subscription.qr": "Вся подписка — %s",
	"share.profile.qr":      "Один профиль — %s",
	"share.scan":            "Кто отсканирует код, получит доступ ко всей подписке. Нажмите Esc, чтобы закрыть окно.",
	"share.scanProfile":     "Код даёт доступ к профилю. Ключи могут подойти к другим серверам. Нажмите Esc, чтобы закрыть окно.",
	"state.Disconnected":    "Отключено",
	"state.Connecting":      "Подключение…",
	"state.Connected":       "Подключено",
	"state.Reconnecting":    "Переподключение…",
	"state.Failed":          "Не удалось подключиться",

	"tray.serviceDown":     "Служба недоступна",
	"tray.starting":        "Запуск службы VPN…",
	"tray.startService":    "Запустить службу",
	"tray.disconnect":      "Отключить",
	"tray.cancelReconnect": "Прекратить попытки",
	"tray.connect":         "Подключить %s",
	"tray.profiles":        "Профили",
	"tray.update":          "Доступно обновление",
	"tray.open":            "Открыть",
	"tray.quit":            "Выход",
	"tray.failed":          "Не удалось: %s",
	"update.available":     "Вышел SplitWay %s",
	"update.ready":         "Можно установить SplitWay %s",

	"note.sample":           "Проверка уведомлений",
	"note.sampleBody":       "Уведомления SplitWay работают.",
	"note.connected":        "VPN подключён",
	"note.connectedBody":    "Подключение установлено.",
	"note.disconnected":     "VPN отключён",
	"note.disconnectedBody": "Соединение завершено.",
	"note.lost":             "Подключение потеряно",
	"note.reconnecting":     "Переподключение…",
	"note.blocked":          " Kill switch включён: трафик заблокирован, пока VPN не вернётся.",
	"note.restored":         "Подключение восстановлено",
	"note.restoredBody":     "VPN снова работает.",
	"note.failed":           "Не удалось подключиться",
	"note.failedDefault":    "VPN не смог подключиться.",
	"note.failover":         "Переключено на запасной профиль",
	"note.failoverBody":     "Не удалось подключиться к %s. Подключаемся к %s…",

	"dialog.chooseApp":      "Выберите программу",
	"dialog.programs":       "Программы (*.exe)",
	"dialog.importRules":    "Импорт правил",
	"dialog.textFiles":      "Текстовые файлы (*.txt)",
	"dialog.allFiles":       "Все файлы",
	"dialog.backupFiles":    "Резервные копии Splitway (*.splitway-backup)",
	"dialog.openBackup":     "Открыть резервную копию",
	"dialog.importPolicy":   "Импорт политики",
	"dialog.policyFiles":    "Политики SplitWay (*.splitway-policy)",
	"dialog.policyTooLarge": "Размер файла политики превышает 4 МиБ.",
	"dialog.policyInvalid":  "Файл политики должен содержать корректный JSON в UTF-8.",

	"err.AUTH_FAILED":         "Сервер отклонил вход: проверьте ключ, имя пользователя или пароль.",
	"err.SERVER_UNREACHABLE":  "Сервер не отвечает. Проверьте подключение к интернету и адрес сервера.",
	"err.ENGINE_START_FAILED": "Не удалось запустить движок VPN. Подробности — в журналах.",
	"err.POLICY_APPLY_FAILED": "Не удалось применить правила маршрутизации. Подробности — в журналах.",
	"err.VERIFY_FAILED":       "Подключение установлено, но трафик через него не проходит.",
	"err.INTERNAL":            "Внутренняя ошибка службы. Подробности — в журналах.",
	"err.DRIVER_MISSING":      "Драйвер OpenVPN не установлен. Восстановите установку: Параметры Windows > Приложения > Splitway.",
}

// tr returns the string for key in lang ("en" or "ru"), formatted with args.
func tr(lang, key string, args ...any) string {
	s := trEN[key]
	if lang == "ru" {
		s = trRU[key]
	}
	if len(args) > 0 {
		return fmt.Sprintf(s, args...)
	}
	return s
}

// errText is the text of a session error: translated for a known code in Russian, else the
// service message (English is the service's own language).
func errText(lang, code, msg string) string {
	if lang == "ru" {
		if s, ok := trRU["err."+code]; ok {
			return s
		}
	}
	return msg
}

var getUserDefaultUILanguage = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage")

// uiLang resolves the language setting ("system", "en", "ru", or "" before the service answered).
func uiLang(setting string) string {
	switch setting {
	case "en", "ru":
		return setting
	}
	if id, _, _ := getUserDefaultUILanguage.Call(); id&0x3ff == 0x19 { // primary language LANG_RUSSIAN
		return "ru"
	}
	return "en"
}
