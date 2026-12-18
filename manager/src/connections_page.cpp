#include "connections_page.h"

#include <QFile>
#include <QFileDialog>
#include <QFileInfo>
#include <QDir>
#include <QFont>
#include <QComboBox>
#include <QFormLayout>
#include <QLineEdit>
#include <QGroupBox>
#include <QHeaderView>
#include <QHBoxLayout>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QPointer>
#include <QRegularExpression>
#include <QTableWidget>
#include <QTableWidgetItem>
#include <QTimer>
#include <QVBoxLayout>

namespace {

QTableWidgetItem *readOnlyCell(const QString &text)
{
    auto *item = new QTableWidgetItem(text);
    item->setFlags(item->flags() & ~Qt::ItemIsEditable);
    return item;
}

QString stringList(const QJsonArray &array)
{
    QStringList values;
    for (const QJsonValue &value : array) {
        const QString text = value.toString();
        if (!text.isEmpty()) values.append(text);
    }
    return values.isEmpty() ? QStringLiteral("—") : values.join(QStringLiteral(", "));
}

bool isOutboundPoolInterface(const QString &name)
{
    static const QRegularExpression pattern(QStringLiteral("^romy-wg[0-9]{1,2}$"));
    return pattern.match(name).hasMatch();
}

} // namespace

ConnectionsPage::ConnectionsPage(CoreApiClient *api, QWidget *parent)
    : QWidget(parent), api_(api)
{
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(0, 0, 0, 0);
    root->setSpacing(10);

    auto *heading = new QHBoxLayout;
    auto *titleBlock = new QVBoxLayout;
    auto *title = new QLabel(tr("Connections & Network Hub"), this);
    QFont titleFont = title->font();
    titleFont.setPointSize(titleFont.pointSize() + 3);
    titleFont.setBold(true);
    title->setFont(titleFont);
    auto *subtitle = new QLabel(
        tr("Administration ingress, Romy's outbound WireGuard pool, and hub routing diagnostics."),
        this);
    subtitle->setObjectName(QStringLiteral("pageSubtitle"));
    subtitle->setWordWrap(true);
    titleBlock->addWidget(title);
    titleBlock->addWidget(subtitle);
    heading->addLayout(titleBlock, 1);
    refreshButton_ = new QPushButton(tr("Refresh"), this);
    connect(refreshButton_, &QPushButton::clicked, this, &ConnectionsPage::refresh);
    heading->addWidget(refreshButton_);
    root->addLayout(heading);

    statusLabel_ = new QLabel(tr("Network status has not been loaded."), this);
    statusLabel_->setWordWrap(true);
    root->addWidget(statusLabel_);

    auto *adminBox = new QGroupBox(tr("Administration WireGuard · wg-admin"), this);
    auto *adminLayout = new QVBoxLayout(adminBox);
    adminSummaryLabel_ = new QLabel(tr("Checking administration interface…"), adminBox);
    adminSummaryLabel_->setWordWrap(true);
    adminKeyLabel_ = new QLabel(tr("Server public key: —"), adminBox);
    adminKeyLabel_->setTextInteractionFlags(Qt::TextSelectableByMouse);
    adminKeyLabel_->setWordWrap(true);
    adminPeerSummaryLabel_ = new QLabel(tr("Peers: —"), adminBox);
    adminPeerSummaryLabel_->setWordWrap(true);
    adminPeerDetails_ = new QPlainTextEdit(adminBox);
    adminPeerDetails_->setReadOnly(true);
    adminPeerDetails_->setMaximumBlockCount(200);
    adminPeerDetails_->setMaximumHeight(105);
    adminPeerDetails_->setPlaceholderText(tr("Public peer details appear here. Private keys are never displayed."));
    adminLayout->addWidget(adminSummaryLabel_);
    adminLayout->addWidget(adminKeyLabel_);
    adminLayout->addWidget(adminPeerSummaryLabel_);
    adminLayout->addWidget(adminPeerDetails_);
    root->addWidget(adminBox);

    auto *poolBox = new QGroupBox(tr("Romy outbound WireGuard pool"), this);
    auto *poolLayout = new QVBoxLayout(poolBox);
    routerSummaryLabel_ = new QLabel(tr("Outbound router status: checking…"), poolBox);
    routerSummaryLabel_->setWordWrap(true);
    poolLayout->addWidget(routerSummaryLabel_);

    interfacesTable_ = new QTableWidget(poolBox);
    interfacesTable_->setColumnCount(6);
    interfacesTable_->setHorizontalHeaderLabels(
        {tr("Interface"), tr("Role"), tr("State"), tr("Address"), tr("MTU"), tr("Actions")});
    interfacesTable_->setEditTriggers(QAbstractItemView::NoEditTriggers);
    interfacesTable_->setSelectionBehavior(QAbstractItemView::SelectRows);
    interfacesTable_->setSelectionMode(QAbstractItemView::SingleSelection);
    interfacesTable_->setAlternatingRowColors(true);
    interfacesTable_->verticalHeader()->setVisible(false);
    interfacesTable_->horizontalHeader()->setStretchLastSection(true);
    interfacesTable_->setMinimumHeight(150);
    poolLayout->addWidget(interfacesTable_);

    auto *poolActions = new QHBoxLayout;
    importButton_ = new QPushButton(tr("Import WireGuard configs…"), poolBox);
    connect(importButton_, &QPushButton::clicked, this, &ConnectionsPage::importWireGuardConfigs);
    connectAllButton_ = new QPushButton(tr("Reconnect outbound pool"), poolBox);
    connect(connectAllButton_, &QPushButton::clicked, this, &ConnectionsPage::connectOutboundPool);
    poolActions->addWidget(importButton_);
    poolActions->addWidget(connectAllButton_);
    poolActions->addStretch(1);
    poolLayout->addLayout(poolActions);
    root->addWidget(poolBox);

    auto *vaultBox = new QGroupBox(tr("Saved outbound routes & encrypted credential vault"), this);
    auto *vaultLayout = new QVBoxLayout(vaultBox);
    credentialsTable_ = new QTableWidget(vaultBox);
    credentialsTable_->setColumnCount(6);
    credentialsTable_->setHorizontalHeaderLabels(
        {tr("Profile"), tr("Provider"), tr("Type"), tr("Endpoint / Interface"), tr("Secret"), tr("Actions")});
    credentialsTable_->setEditTriggers(QAbstractItemView::NoEditTriggers);
    credentialsTable_->setSelectionBehavior(QAbstractItemView::SelectRows);
    credentialsTable_->setSelectionMode(QAbstractItemView::SingleSelection);
    credentialsTable_->setAlternatingRowColors(true);
    credentialsTable_->verticalHeader()->setVisible(false);
    credentialsTable_->horizontalHeader()->setStretchLastSection(true);
    credentialsTable_->setMinimumHeight(130);
    vaultLayout->addWidget(credentialsTable_);

    auto *credentialFormBox = new QGroupBox(tr("Add an outbound route or proxy profile"), vaultBox);
    auto *credentialForm = new QFormLayout(credentialFormBox);
    credentialName_ = new QLineEdit(credentialFormBox);
    credentialName_->setPlaceholderText(tr("e.g. hide.me Netherlands"));
    credentialProvider_ = new QComboBox(credentialFormBox);
    credentialProvider_->addItem(tr("hide.me (paid VPN)"), QStringLiteral("hide.me"));
    credentialProvider_->addItem(tr("Custom provider"), QStringLiteral("custom"));
    credentialKind_ = new QComboBox(credentialFormBox);
    credentialKind_->addItem(tr("WireGuard interface"), QStringLiteral("wireguard_iface"));
    credentialKind_->addItem(tr("SOCKS5 proxy"), QStringLiteral("socks5_proxy"));
    credentialKind_->addItem(tr("HTTP proxy"), QStringLiteral("http_proxy"));
    credentialEndpoint_ = new QLineEdit(credentialFormBox);
    credentialEndpoint_->setPlaceholderText(tr("romy-wg0 or proxy.example.com:1080"));
    credentialDNS_ = new QLineEdit(credentialFormBox);
    credentialDNS_->setPlaceholderText(tr("Optional in-tunnel DNS, e.g. 10.130.0.1"));
    credentialUsername_ = new QLineEdit(credentialFormBox);
    credentialUsername_->setPlaceholderText(tr("Optional proxy username"));
    credentialSecret_ = new QLineEdit(credentialFormBox);
    credentialSecret_->setEchoMode(QLineEdit::Password);
    credentialSecret_->setPlaceholderText(tr("Proxy password / token (encrypted at rest)"));
    credentialForm->addRow(tr("Profile name"), credentialName_);
    credentialForm->addRow(tr("Provider"), credentialProvider_);
    credentialForm->addRow(tr("Connection type"), credentialKind_);
    credentialForm->addRow(tr("Endpoint / interface"), credentialEndpoint_);
    credentialForm->addRow(tr("In-tunnel DNS"), credentialDNS_);
    credentialForm->addRow(tr("Username"), credentialUsername_);
    credentialForm->addRow(tr("Password / token"), credentialSecret_);
    auto *credentialActions = new QHBoxLayout;
    auto *credentialHint = new QLabel(
        tr("Secrets are written to Core's AES-256-GCM vault; they are never returned to Manager."),
        credentialFormBox);
    credentialHint->setWordWrap(true);
    saveCredentialButton_ = new QPushButton(tr("Save profile"), credentialFormBox);
    connect(saveCredentialButton_, &QPushButton::clicked, this, &ConnectionsPage::saveCredential);
    credentialActions->addWidget(credentialHint, 1);
    credentialActions->addWidget(saveCredentialButton_);
    credentialForm->addRow(credentialActions);
    vaultLayout->addWidget(credentialFormBox);
    root->addWidget(vaultBox);

    auto *hubBox = new QGroupBox(tr("Hub routing · read-only diagnostics"), this);
    auto *hubLayout = new QVBoxLayout(hubBox);
    hubForwardingLabel_ = new QLabel(tr("IPv4 forwarding: checking…"), hubBox);
    hubLayout->addWidget(hubForwardingLabel_);
    routeDetails_ = new QPlainTextEdit(hubBox);
    routeDetails_->setReadOnly(true);
    routeDetails_->setMaximumBlockCount(300);
    routeDetails_->setMinimumHeight(130);
    hubLayout->addWidget(routeDetails_);
    root->addWidget(hubBox);
    root->addStretch(1);

    if (api_) {
        connect(api_, &CoreApiClient::requestSucceeded, this,
                [this](const QString &endpoint, const QJsonObject &response) {
            if (endpoint == QStringLiteral("network/wireguard")) {
                showWireGuard(response);
            } else if (endpoint == QStringLiteral("network/hub")) {
                showHub(response);
            } else if (endpoint == QStringLiteral("credentials")) {
                if (response.value(QStringLiteral("credentials")).isArray()) {
                    showCredentials(response);
                } else if (response.value(QStringLiteral("credential")).isObject()) {
                    statusLabel_->setText(tr("Credential profile saved in Core's encrypted vault."));
                    credentialSecret_->clear();
                    api_->getJson(QStringLiteral("credentials"));
                }
            } else if (endpoint.startsWith(QStringLiteral("credentials/"))) {
                if (endpoint.endsWith(QStringLiteral("/test"))) {
                    statusLabel_->setText(response.value(QStringLiteral("message")).toString(tr("Credential test succeeded.")));
                } else {
                    statusLabel_->setText(tr("Credential profile removed."));
                    api_->getJson(QStringLiteral("credentials"));
                }
            } else if (endpoint == QStringLiteral("network/wireguard/split-tunnel-batch")
                       || endpoint == QStringLiteral("network/wireguard/connect")
                       || endpoint == QStringLiteral("network/wireguard/teardown")) {
                const QString message = response.value(QStringLiteral("message")).toString();
                statusLabel_->setText(message.isEmpty() ? tr("Network operation accepted.") : message);
                QTimer::singleShot(1200, this, &ConnectionsPage::refresh);
            }
        });
        connect(api_, &CoreApiClient::requestFailed, this,
                [this](const QString &endpoint, const QString &message) {
            showFailure(endpoint, message);
        });
    }
}

void ConnectionsPage::refresh()
{
    if (!api_) return;
    statusLabel_->setText(tr("Refreshing network interfaces, admin peer status, routes, and router…"));
    refreshButton_->setEnabled(false);
    api_->getJson(QStringLiteral("network/wireguard"));
    api_->getJson(QStringLiteral("network/hub"));
    api_->getJson(QStringLiteral("credentials"));
    QTimer::singleShot(1500, this, [this]() {
        if (refreshButton_) refreshButton_->setEnabled(true);
    });
}

void ConnectionsPage::showWireGuard(const QJsonObject &response)
{
    const QJsonObject wireguard = response.value(QStringLiteral("wireguard")).toObject();
    const QJsonArray interfaces = wireguard.value(QStringLiteral("interfaces")).toArray();
    interfacesTable_->setRowCount(interfaces.size());
    for (int row = 0; row < interfaces.size(); ++row) {
        const QJsonObject iface = interfaces.at(row).toObject();
        const QString name = iface.value(QStringLiteral("name")).toString();
        const bool up = iface.value(QStringLiteral("up")).toBool();
        const QJsonArray addresses = iface.value(QStringLiteral("addresses")).toArray();
        const QString state = up && !addresses.isEmpty() ? tr("UP") : tr("DOWN / no address");
        const QString role = name == QStringLiteral("wg-admin")
            ? tr("Administration ingress")
            : isOutboundPoolInterface(name)
                ? tr("Outbound pool")
                : tr("Unmanaged / other");
        interfacesTable_->setItem(row, 0, readOnlyCell(name));
        interfacesTable_->setItem(row, 1, readOnlyCell(role));
        interfacesTable_->setItem(row, 2, readOnlyCell(state));
        interfacesTable_->setItem(row, 3, readOnlyCell(stringList(addresses)));
        interfacesTable_->setItem(row, 4,
            readOnlyCell(QString::number(iface.value(QStringLiteral("mtu")).toInt())));
        if (isOutboundPoolInterface(name)) {
            auto *actions = new QWidget(interfacesTable_);
            auto *layout = new QHBoxLayout(actions);
            layout->setContentsMargins(2, 0, 2, 0);
            auto *connectButton = new QPushButton(up ? tr("Reconnect") : tr("Connect"), actions);
            connectButton->setProperty("interfaceName", name);
            connect(connectButton, &QPushButton::clicked, this, [this, connectButton, name]() {
                connectButton->setEnabled(false);
                api_->postJson(QStringLiteral("network/wireguard/connect"),
                               QJsonObject{{QStringLiteral("interface"), name}});
                const QPointer<QPushButton> safeButton(connectButton);
            QTimer::singleShot(5000, this, [safeButton]() { if (safeButton) safeButton->setEnabled(true); });
            });
            auto *removeButton = new QPushButton(tr("Teardown"), actions);
            removeButton->setProperty("interfaceName", name);
            connect(removeButton, &QPushButton::clicked, this, [this, name]() {
                const auto answer = QMessageBox::question(
                    this, tr("Teardown outbound route"),
                    tr("Stage teardown of %1? Only this Romy-managed outbound route is affected.").arg(name),
                    QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
                if (answer != QMessageBox::Yes) return;
                api_->postJson(QStringLiteral("network/wireguard/teardown"),
                               QJsonObject{{QStringLiteral("interface"), name}});
            });
            layout->addWidget(connectButton);
            layout->addWidget(removeButton);
            interfacesTable_->setCellWidget(row, 5, actions);
        } else {
            interfacesTable_->setItem(row, 5, readOnlyCell(tr("Managed elsewhere")));
        }
    }
    const QJsonObject proxy = response.value(QStringLiteral("outbound_proxy")).toObject();
    const QString mode = proxy.value(QStringLiteral("mode")).toString(tr("inactive"));
    const QStringList poolNames = [&]() {
        QStringList result;
        const QJsonArray names = proxy.value(QStringLiteral("active_wg_ifaces")).toArray();
        for (const auto &name : names) result.append(name.toString());
        return result;
    }();
    routerSummaryLabel_->setText(
        tr("Router: %1 · %2 · %3 active outbound route(s) · %4")
            .arg(proxy.value(QStringLiteral("active")).toBool() ? tr("ACTIVE") : tr("INACTIVE"))
            .arg(proxy.value(QStringLiteral("mode")).toString(tr("inactive")))
            .arg(proxy.value(QStringLiteral("active_wg_count")).toInt())
            .arg(poolNames.isEmpty() ? tr("no active pool interfaces") : poolNames.join(QStringLiteral(", "))));
    statusLabel_->setText(tr("WireGuard interface inventory refreshed."));
}

void ConnectionsPage::showHub(const QJsonObject &response)
{
    const QJsonObject hub = response.value(QStringLiteral("hub")).toObject();
    const QJsonObject admin = hub.value(QStringLiteral("admin_wireguard")).toObject();
    const QJsonObject iface = admin.value(QStringLiteral("interface")).toObject();
    const QStringList addresses = [&]() {
        QStringList result;
        const QJsonArray values = iface.value(QStringLiteral("addresses")).toArray();
        for (const auto &value : values) result.append(value.toString());
        return result;
    }();

    if (admin.value(QStringLiteral("present")).toBool()) {
        adminSummaryLabel_->setText(
            tr("wg-admin: %1 · %2 · MTU %3 · listen port %4")
                .arg(iface.value(QStringLiteral("up")).toBool() ? tr("UP") : tr("DOWN"))
                .arg(addresses.isEmpty() ? tr("no address") : addresses.join(QStringLiteral(", ")))
                .arg(iface.value(QStringLiteral("mtu")).toInt())
                .arg(admin.value(QStringLiteral("listen_port")).toInt() > 0
                         ? QString::number(admin.value(QStringLiteral("listen_port")).toInt())
                         : tr("not readable")));
    } else {
        adminSummaryLabel_->setText(tr("wg-admin is not present on this host."));
    }

    const QString publicKey = admin.value(QStringLiteral("public_key")).toString();
    adminKeyLabel_->setText(publicKey.isEmpty()
        ? tr("Server public key: unavailable")
        : tr("Server public key: %1").arg(publicKey));
    const QJsonArray peers = admin.value(QStringLiteral("peers")).toArray();
    adminPeerSummaryLabel_->setText(
        tr("%1 configured peer(s) · peer details %2")
            .arg(peers.size())
            .arg(admin.value(QStringLiteral("details_available")).toBool() ? tr("available") : tr("unavailable")));
    QStringList peerLines;
    for (const auto &value : peers) {
        const QJsonObject peer = value.toObject();
        peerLines.append(tr("Peer %1").arg(peer.value(QStringLiteral("public_key")).toString()));
        peerLines.append(tr("  Endpoint: %1").arg(peer.value(QStringLiteral("endpoint")).toString(tr("—"))));
        peerLines.append(tr("  Allowed IPs: %1").arg(peer.value(QStringLiteral("allowed_ips")).toString(tr("—"))));
        peerLines.append(tr("  Latest handshake: %1").arg(peer.value(QStringLiteral("latest_handshake")).toString(tr("—"))));
        peerLines.append(tr("  Transfer: %1").arg(peer.value(QStringLiteral("transfer")).toString(tr("—"))));
        peerLines.append(tr("  Keepalive: %1").arg(peer.value(QStringLiteral("persistent_keepalive")).toString(tr("—"))));
    }
    const QString note = admin.value(QStringLiteral("details_note")).toString();
    if (!note.isEmpty()) peerLines.append(note);
    adminPeerDetails_->setPlainText(peerLines.isEmpty()
        ? tr("No peer details available. Private keys are never returned.")
        : peerLines.join(QLatin1Char('\n')));

    hubForwardingLabel_->setText(
        tr("IPv4 forwarding: %1")
            .arg(hub.value(QStringLiteral("ipv4_forwarding")).toBool() ? tr("ENABLED") : tr("DISABLED")));
    QStringList lines;
    lines.append(tr("IPv4 routes:"));
    for (const auto &value : hub.value(QStringLiteral("ipv4_routes")).toArray()) {
        lines.append(QStringLiteral("  ") + value.toString());
    }
    lines.append(QString());
    lines.append(tr("IPv4 policy rules:"));
    for (const auto &value : hub.value(QStringLiteral("ipv4_rules")).toArray()) {
        lines.append(QStringLiteral("  ") + value.toString());
    }
    for (const auto &value : hub.value(QStringLiteral("notes")).toArray()) {
        lines.append(QString());
        lines.append(tr("Note: ") + value.toString());
    }
    routeDetails_->setPlainText(lines.join(QLatin1Char('\n')));
}

void ConnectionsPage::showCredentials(const QJsonObject &response)
{
    const QJsonArray credentials = response.value(QStringLiteral("credentials")).toArray();
    credentialsTable_->setRowCount(credentials.size());
    for (int row = 0; row < credentials.size(); ++row) {
        const QJsonObject item = credentials.at(row).toObject();
        const QString id = item.value(QStringLiteral("id")).toString();
        const QString kind = item.value(QStringLiteral("kind")).toString();
        credentialsTable_->setItem(row, 0, readOnlyCell(item.value(QStringLiteral("name")).toString()));
        credentialsTable_->setItem(row, 1, readOnlyCell(item.value(QStringLiteral("provider")).toString()));
        credentialsTable_->setItem(row, 2, readOnlyCell(kind));
        credentialsTable_->setItem(row, 3, readOnlyCell(item.value(QStringLiteral("endpoint")).toString()));
        credentialsTable_->setItem(row, 4, readOnlyCell(
            item.value(QStringLiteral("has_secret")).toBool() ? tr("Encrypted") : tr("No secret")));
        auto *actions = new QWidget(credentialsTable_);
        auto *layout = new QHBoxLayout(actions);
        layout->setContentsMargins(2, 0, 2, 0);
        auto *testButton = new QPushButton(tr("Test"), actions);
        connect(testButton, &QPushButton::clicked, this, [this, id, testButton]() {
            testButton->setEnabled(false);
            api_->postJson(QStringLiteral("credentials/%1/test").arg(id), QJsonObject{});
            const QPointer<QPushButton> safeButton(testButton);
            QTimer::singleShot(15000, this, [safeButton]() { if (safeButton) safeButton->setEnabled(true); });
        });
        auto *removeButton = new QPushButton(tr("Remove"), actions);
        connect(removeButton, &QPushButton::clicked, this, [this, id, item]() {
            const auto answer = QMessageBox::question(
                this, tr("Remove saved profile"),
                tr("Remove the saved profile “%1” from Core's encrypted vault?")
                    .arg(item.value(QStringLiteral("name")).toString()),
                QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
            if (answer == QMessageBox::Yes) {
                api_->deleteJson(QStringLiteral("credentials/%1").arg(id));
            }
        });
        layout->addWidget(testButton);
        layout->addWidget(removeButton);
        credentialsTable_->setCellWidget(row, 5, actions);
    }
}

void ConnectionsPage::saveCredential()
{
    const QString name = credentialName_->text().trimmed();
    const QString endpoint = credentialEndpoint_->text().trimmed();
    if (name.isEmpty() || endpoint.isEmpty()) {
        QMessageBox::warning(this, tr("Missing profile information"),
                             tr("Enter both a profile name and endpoint/interface."));
        return;
    }
    const QString kind = credentialKind_->currentData().toString();
    if (kind == QStringLiteral("wireguard_iface") && !isOutboundPoolInterface(endpoint)) {
        QMessageBox::warning(this, tr("Not a Romy outbound interface"),
                             tr("Only romy-wgN interfaces may be saved as outbound pool routes. The inbound wg-admin interface is not an outbound route."));
        return;
    }
    saveCredentialButton_->setEnabled(false);
    const QJsonObject payload{
        {QStringLiteral("name"), name},
        {QStringLiteral("provider"), credentialProvider_->currentData().toString()},
        {QStringLiteral("kind"), kind},
        {QStringLiteral("endpoint"), endpoint},
        {QStringLiteral("tunnel_dns"), credentialDNS_->text().trimmed()},
        {QStringLiteral("username"), credentialUsername_->text().trimmed()},
        {QStringLiteral("secret"), credentialSecret_->text()}
    };
    api_->postJson(QStringLiteral("credentials"), payload);
    QTimer::singleShot(10000, this, [this]() {
        if (saveCredentialButton_) saveCredentialButton_->setEnabled(true);
    });
}

void ConnectionsPage::showFailure(const QString &endpoint, const QString &message)
{
    if (endpoint.startsWith(QStringLiteral("network/")) || endpoint.startsWith(QStringLiteral("credentials"))) {
        statusLabel_->setText(tr("%1: %2").arg(endpoint, message));
        if (endpoint == QStringLiteral("credentials")) api_->getJson(QStringLiteral("credentials"));
    }
}

void ConnectionsPage::importWireGuardConfigs()
{
    const QStringList paths = QFileDialog::getOpenFileNames(
        this, tr("Import split-tunnel WireGuard configs"), QDir::homePath(),
        tr("WireGuard config files (*.conf *.txt)"));
    if (paths.isEmpty()) return;
    if (paths.size() > 16) {
        QMessageBox::warning(this, tr("Too many configs"),
                             tr("Import at most 16 WireGuard configurations per batch."));
        return;
    }

    QJsonArray files;
    for (const QString &path : paths) {
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly | QIODevice::Text)) {
            QMessageBox::warning(this, tr("Could not read config"),
                                 tr("%1: %2").arg(path, file.errorString()));
            return;
        }
        const QString raw = QString::fromUtf8(file.readAll());
        files.append(QJsonObject{
            {QStringLiteral("filename"), QFileInfo(path).fileName()},
            {QStringLiteral("raw_config"), raw}
        });
    }

    statusLabel_->setText(tr("Validating and staging %1 outbound route configuration(s)…").arg(files.size()));
    importButton_->setEnabled(false);
    api_->postJson(QStringLiteral("network/wireguard/split-tunnel-batch"),
                   QJsonObject{
                       {QStringLiteral("files"), files},
                       {QStringLiteral("replace_existing"), false}
                   });
    QTimer::singleShot(5000, this, [this]() {
        if (importButton_) importButton_->setEnabled(true);
    });
}

void ConnectionsPage::connectOutboundPool()
{
    const auto answer = QMessageBox::question(
        this, tr("Reconnect outbound pool"),
        tr("Reconnect all installed Romy-managed romy-wgN outbound routes? "
           "The wg-admin administration interface and other host WireGuard interfaces are not affected."),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) return;
    connectAllButton_->setEnabled(false);
    api_->postJson(QStringLiteral("network/wireguard/connect"),
                   QJsonObject{{QStringLiteral("all"), true}});
    QTimer::singleShot(5000, this, [this]() {
        if (connectAllButton_) connectAllButton_->setEnabled(true);
    });
}
