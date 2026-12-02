import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules.Plugins

PluginComponent {
    id: root

    readonly property string trkPath: pluginData.trkPath || (Quickshell.env("HOME") + "/.local/bin/trk")
    readonly property int refreshSeconds: Number(pluginData.refreshSeconds) || 60
    readonly property string webUrl: pluginData.webUrl || "http://127.0.0.1:7731"

    property string period: "today" // today | week | month
    property string view: "apps" // apps | projects

    // Parsed reports: {totals, groups} or {error}; null until the first answer.
    property var today: null
    property var selected: null

    readonly property var shown: period === "today" ? today : selected
    readonly property var rows: !shown || shown.error ? [] : (view === "apps" ? appRows(shown.groups) : projectRows(shown.groups))
    readonly property int maxSeconds: rows.length ? rows[0].seconds : 0
    readonly property string pillText: !today ? "…" : today.error ? "!" : fmt(today.totals.active || 0)

    function pad(n) {
        return n < 10 ? "0" + n : "" + n;
    }

    function isoDay(d) {
        return d.getFullYear() + "-" + pad(d.getMonth() + 1) + "-" + pad(d.getDate());
    }

    // Weeks start on Monday.
    function periodStart(p, now) {
        const d = new Date(now.getFullYear(), now.getMonth(), now.getDate());
        if (p === "week")
            d.setDate(d.getDate() - (d.getDay() + 6) % 7);
        else if (p === "month")
            d.setDate(1);
        return d;
    }

    // Same rendering as trk's text report: 45s, 6m, 1h05m.
    function fmt(s) {
        if (s < 60)
            return s + "s";
        const m = Math.round(s / 60);
        if (m < 60)
            return m + "m";
        return Math.floor(m / 60) + "h" + pad(m % 60) + "m";
    }

    function byDuration(a, b) {
        return b.seconds - a.seconds || (a.key < b.key ? -1 : a.key > b.key ? 1 : 0);
    }

    // Sums programs across projects. (personal) has no program children and stays one row.
    function appRows(groups) {
        const sum = {};
        for (const g of groups) {
            const kids = g.children || [];
            if (!kids.length)
                sum[g.key] = (sum[g.key] || 0) + g.seconds;
            for (const c of kids)
                sum[c.key] = (sum[c.key] || 0) + c.seconds;
        }
        return Object.keys(sum).map(k => ({
                    key: k,
                    seconds: sum[k],
                    detail: ""
                })).sort(byDuration);
    }

    function projectRows(groups) {
        return groups.map(g => ({
                    key: g.key,
                    seconds: g.seconds,
                    detail: (g.children || []).slice(0, 3).map(c => c.key + " " + fmt(c.seconds)).join(" · ")
                }));
    }

    // Never pass --include-personal or group by title: personal windows stay a single opaque line.
    // Run through sh: a binary that fails to start would otherwise never call back.
    function query(p) {
        const now = new Date();
        const args = ["sh", "-c", 'exec "$0" "$@"', trkPath, "report", "--json", "--by", "project,program", "--from", isoDay(periodStart(p, now)), "--to", isoDay(now)];
        Proc.runCommand(null, args, (out, code) => {
            let data;
            if (code !== 0) {
                data = {
                    error: "could not run " + root.trkPath + " (exit " + code + ")"
                };
            } else {
                try {
                    const r = JSON.parse(out);
                    data = {
                        totals: r.totals || {},
                        groups: r.groups || []
                    };
                } catch (e) {
                    data = {
                        error: "unreadable trk output"
                    };
                }
            }
            if (p === "today")
                root.today = data;
            else if (p === root.period)
                root.selected = data;
        }, 0, 10000, root);
    }

    // Same period and grouping as the popout; the web server runs as its own user unit.
    function openWeb() {
        const now = new Date();
        const by = view === "apps" ? "program" : "project,program";
        const url = webUrl + "/?tab=report&from=" + isoDay(periodStart(period, now)) + "&to=" + isoDay(now) + "&by=" + by;
        Proc.runCommand(null, ["xdg-open", url], () => {}, 0, 10000, root);
    }

    // Longer periods are only queried while the popout is open.
    function refresh() {
        query("today");
        if (period !== "today" && interactionActive)
            query(period);
    }

    onPeriodChanged: {
        selected = null;
        if (period !== "today")
            query(period);
    }
    onInteractionActiveChanged: if (interactionActive)
        refresh()

    Timer {
        interval: root.refreshSeconds * 1000
        running: true
        repeat: true
        triggeredOnStart: true
        onTriggered: root.refresh()
    }

    component Chip: Rectangle {
        id: chip
        property string label
        property bool active
        signal clicked

        height: 28
        width: chipText.implicitWidth + Theme.spacingL
        radius: height / 2
        color: active ? Theme.withAlpha(Theme.primary, 0.18) : (chipArea.containsMouse ? Theme.withAlpha(Theme.primary, 0.08) : Theme.withAlpha(Theme.outline, 0.12))
        border.color: active ? Theme.primary : "transparent"
        border.width: 1

        StyledText {
            id: chipText
            anchors.centerIn: parent
            text: chip.label
            font.pixelSize: Theme.fontSizeSmall
            color: chip.active ? Theme.primary : Theme.surfaceText
        }

        MouseArea {
            id: chipArea
            anchors.fill: parent
            hoverEnabled: true
            cursorShape: Qt.PointingHandCursor
            onClicked: chip.clicked()
        }
    }

    horizontalBarPill: Component {
        Row {
            spacing: Theme.spacingXS
            DIcon {
                anchors.verticalCenter: parent.verticalCenter
                name: "schedule"
                size: root.iconSize
                color: root.today?.error ? Theme.error : Theme.widgetIconColor
            }
            StyledText {
                anchors.verticalCenter: parent.verticalCenter
                text: root.pillText
                font.pixelSize: root.textSize
                font.features: {
                    "tnum": 1
                }
                color: Theme.widgetTextColor
            }
        }
    }

    verticalBarPill: Component {
        Column {
            spacing: Theme.spacingXXS
            DIcon {
                anchors.horizontalCenter: parent.horizontalCenter
                name: "schedule"
                size: root.iconSize
                color: root.today?.error ? Theme.error : Theme.widgetIconColor
            }
            StyledText {
                anchors.horizontalCenter: parent.horizontalCenter
                text: root.pillText
                font.pixelSize: root.textSize
                color: Theme.widgetTextColor
            }
        }
    }

    popoutWidth: 380
    popoutHeight: 520

    popoutContent: Component {
        PopoutComponent {
            id: pop
            headerText: "Time tracked"
            detailsText: {
                const t = root.shown?.totals;
                if (!t)
                    return "";
                return "active " + root.fmt(t.active || 0) + " · personal " + root.fmt(t.personal || 0) + " · idle " + root.fmt(t.idle || 0);
            }

            Column {
                width: parent.width
                spacing: Theme.spacingM

                Row {
                    id: chips
                    spacing: Theme.spacingXS

                    Repeater {
                        model: [["today", "Today"], ["week", "Week"], ["month", "Month"]]
                        Chip {
                            required property var modelData
                            label: modelData[1]
                            active: root.period === modelData[0]
                            onClicked: root.period = modelData[0]
                        }
                    }

                    Item {
                        width: Theme.spacingL
                        height: 1
                    }

                    Repeater {
                        model: [["apps", "Apps"], ["projects", "Projects"]]
                        Chip {
                            required property var modelData
                            label: modelData[1]
                            active: root.view === modelData[0]
                            onClicked: root.view = modelData[0]
                        }
                    }
                }

                // Own row: the 380px popout has no room left beside the period and view chips.
                Chip {
                    id: webChip
                    label: "Open in browser"
                    onClicked: root.openWeb()
                }

                StyledText {
                    visible: root.rows.length === 0
                    width: parent.width
                    wrapMode: Text.Wrap
                    text: !root.shown ? "Loading…" : (root.shown.error || "Nothing tracked yet.")
                    color: root.shown?.error ? Theme.error : Theme.surfaceVariantText
                    font.pixelSize: Theme.fontSizeMedium
                }

                ListView {
                    width: parent.width
                    height: root.popoutHeight - pop.headerHeight - pop.detailsHeight - chips.height - webChip.height - Theme.spacingM * 5
                    clip: true
                    spacing: Theme.spacingS
                    model: root.rows

                    delegate: Column {
                        id: row
                        required property var modelData
                        // (personal), (no project), (unknown)
                        readonly property bool placeholder: modelData.key.startsWith("(")

                        width: ListView.view.width
                        spacing: 2

                        Item {
                            width: parent.width
                            height: name.implicitHeight

                            StyledText {
                                id: name
                                anchors.left: parent.left
                                anchors.right: dur.left
                                anchors.rightMargin: Theme.spacingS
                                text: row.modelData.key
                                elide: Text.ElideRight
                                font.pixelSize: Theme.fontSizeMedium
                                color: row.placeholder ? Theme.surfaceVariantText : Theme.surfaceText
                            }

                            StyledText {
                                id: dur
                                anchors.right: parent.right
                                text: root.fmt(row.modelData.seconds)
                                font.pixelSize: Theme.fontSizeMedium
                                font.features: {
                                    "tnum": 1
                                }
                                color: Theme.surfaceText
                            }
                        }

                        Rectangle {
                            width: parent.width
                            height: 6
                            radius: 3
                            color: Theme.surfaceContainerHigh

                            Rectangle {
                                width: root.maxSeconds ? parent.width * row.modelData.seconds / root.maxSeconds : 0
                                height: parent.height
                                radius: 3
                                color: row.placeholder ? Theme.outline : Theme.primary
                            }
                        }

                        StyledText {
                            visible: row.modelData.detail !== ""
                            width: parent.width
                            text: row.modelData.detail
                            elide: Text.ElideRight
                            font.pixelSize: Theme.fontSizeSmall
                            color: Theme.surfaceVariantText
                        }
                    }
                }
            }
        }
    }
}
