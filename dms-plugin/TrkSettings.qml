import QtQuick
import Quickshell
import qs.Common
import qs.DCommon.Widgets
import qs.Modules.Plugins

PluginSettings {
    id: root
    pluginId: "trk"

    StringSetting {
        settingKey: "trkPath"
        label: "trk binary"
        description: "The shell's PATH usually lacks ~/.local/bin, hence an absolute path."
        placeholder: Quickshell.env("HOME") + "/.local/bin/trk"
        defaultValue: Quickshell.env("HOME") + "/.local/bin/trk"
    }

    StringSetting {
        settingKey: "webUrl"
        label: "Web UI"
        description: "Address of trk serve, opened by the popout's \"Open in browser\"."
        placeholder: "http://127.0.0.1:7731"
        defaultValue: "http://127.0.0.1:7731"
    }

    SelectionSetting {
        settingKey: "refreshSeconds"
        label: "Refresh"
        description: "trk writes open spans every ~30s, so faster refreshes show nothing new."
        options: [
            { label: "30 seconds", value: "30" },
            { label: "1 minute", value: "60" },
            { label: "5 minutes", value: "300" }
        ]
        defaultValue: "60"
    }
}
