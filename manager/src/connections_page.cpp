#include "connections_page.h"

#include <QCheckBox>
#include <QComboBox>
#include <QDialog>
#include <QDialogButtonBox>
#include <QDir>
#include <QDragEnterEvent>
#include <QDragLeaveEvent>
#include <QDropEvent>
#include <QFile>
#include <QFileDialog>
#include <QFileInfo>
#include <QFormLayout>
#include <QFrame>
#include <QGridLayout>
#include <QGroupBox>
#include <QHBoxLayout>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QMimeData>
#include <QPlainTextEdit>
#include <QPointer>
#include <QPushButton>
#include <QRegularExpression>
#include <QScrollArea>
#include <QSet>
#include <QStyle>
#include <QTimer>
#include <QToolButton>
#include <QUrl>
#include <QVBoxLayout>
#include <QWidget>

#include <algorithm>
#include <functional>

namespace {

bool isOutboundPoolInterface(const QString &name)
{
    static const QRegularExpression pattern(QStringLiteral("^romy-wg[0-9]{1,2}$"));
    return pattern.match(name).hasMatch();
}

QStringList addressList(const QJsonArray &array)
{
    QStringList values;
    for (const QJsonValue &value : array) {
        const QString address = value.toString();
        if (!address.isEmpty()) values.append(address);
    }
    return values;
}

QString joinAddresses(const QJsonArray &array)
{
    const QStringList values = addressList(array);
    return values.isEmpty() ? QObject::tr("No address assigned") : values.join(QStringLiteral(", "));
}

QLabel *makePill(const QString &text, const QString &variant, QWidget *parent)
{
    auto *pill = new QLabel(text, parent);
    pill->setObjectName(variant);
    pill->setAlignment(Qt::AlignCenter);
    pill->setMinimumHeight(28);
    pill->setContentsMargins(10, 3, 10, 3);
    return pill;
}

QFrame *makeCard(QWidget *parent, const QString &objectName = QStringLiteral("surfaceCard"))
{
    auto *frame = new QFrame(parent);
    frame->setObjectName(objectName);
    frame->setFrameShape(QFrame::NoFrame);
    return frame;
}

QLabel *makeSectionTitle(const QString &text, QWidget *parent)
{
    auto *label = new QLabel(text, parent);
    label->setObjectName(QStringLiteral("sectionTitle"));
    return label;
}

void clearLayout(QLayout *layout)
{
    while (QLayoutItem *item = layout->takeAt(0)) {
        if (QWidget *widget = item->widget()) {
            widget->deleteLater();
        }
        if (QLayout *child = item->layout()) {
            clearLayout(child);
            delete child;
        }
        delete item;
    }
}

QString providerKindLabel(const QString &kind)
{
    if (kind == QStringLiteral("wireguard_iface")) return QObject::tr("WireGuard");
    if (kind == QStringLiteral("socks5_proxy")) return QObject::tr("SOCKS5 proxy");
    if (kind == QStringLiteral("http_proxy")) return QObject::tr("HTTP proxy");
    return kind;
}

class WireGuardDropZone final : public QFrame
{
public:
    explicit WireGuardDropZone(QWidget *parent = nullptr)
        : QFrame(parent)
    {
        setObjectName(QStringLiteral("wireGuardDropZone"));
        setAcceptDrops(true);
        setMinimumHeight(112);
        setCursor(Qt::PointingHandCursor);
    }

    std::function<void(const QStringList &)> filesDropped;

protected:
    void dragEnterEvent(QDragEnterEvent *event) override
    {
        if (event->mimeData()->hasUrls()) {
            event->acceptProposedAction();
            setProperty("dragActive", true);
            style()->unpolish(this);
            style()->polish(this);
            return;
        }
        event->ignore();
    }

    void dragLeaveEvent(QDragLeaveEvent *event) override
    {
        setProperty("dragActive", false);
        style()->unpolish(this);
        style()->polish(this);
        event->accept();
    }

    void dropEvent(QDropEvent *event) override
    {
        QStringList paths;
        for (const QUrl &url : event->mimeData()->urls()) {
            if (!url.isLocalFile()) continue;
            const QString path = url.toLocalFile();
            const QString suffix = QFileInfo(path).suffix().toLower();
            if (suffix == QStringLiteral("conf") || suffix == QStringLiteral("txt")) {
                paths.append(path);
            }
        }
        setProperty("dragActive", false);
        style()->unpolish(this);
        style()->polish(this);
        if (!paths.isEmpty() && filesDropped) {
            filesDropped(paths);
            event->acceptProposedAction();
        } else {
            event->ignore();
        }
    }
};

} // namespace

ConnectionsPage::ConnectionsPage(CoreApiClient *api, QWidget *parent)
    : QWidget(parent)
    , api_(api)
{
    setObjectName(QStringLiteral("connectionsPage"));

    auto *scroll = new QScrollArea(this);
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);
    scroll->setHorizontalScrollBarPolicy(Qt::ScrollBarAsNeeded);

    auto *content = new QWidget(scroll);
    auto *root = new QVBoxLayout(content);
    root->setContentsMargins(18, 14, 18, 22);
    root->setSpacing(16);

    // Page heading: action-oriented, with one status line and one refresh action.
    auto *heading = new QHBoxLayout;
    auto *headingText = new QVBoxLayout;
    headingText->setSpacing(3);
    auto *title = new QLabel(tr("Connections & Outbound Routing"), content);
    title->setObjectName(QStringLiteral("pageTitle"));
    auto *subtitle = new QLabel(
        tr("Manage the routes Romy uses for research and network access. Your workstation's normal connection stays separate."),
        content);
    subtitle->setObjectName(QStringLiteral("pageSubtitle"));
    subtitle->setWordWrap(true);
    headingText->addWidget(title);
    headingText->addWidget(subtitle);
    heading->addLayout(headingText, 1);
    refreshButton_ = new QPushButton(tr("↻  Refresh status"), content);
    refreshButton_->setObjectName(QStringLiteral("secondaryBtn"));
    refreshButton_->setMinimumWidth(160);
    connect(refreshButton_, &QPushButton::clicked, this, &ConnectionsPage::refresh);
    heading->addWidget(refreshButton_, 0, Qt::AlignVCenter);
    root->addLayout(heading);

    statusLabel_ = new QLabel(tr("Waiting for Romy Core…"), content);
    statusLabel_->setObjectName(QStringLiteral("connectionStatus"));
    statusLabel_->setWordWrap(true);
    statusLabel_->setMinimumHeight(34);
    root->addWidget(statusLabel_);

    // Pool overview banner: the primary everyday action lives here.
    auto *poolHero = makeCard(content, QStringLiteral("poolHero"));
    auto *heroLayout = new QVBoxLayout(poolHero);
    heroLayout->setContentsMargins(18, 15, 18, 15);
    heroLayout->setSpacing(10);

    auto *heroTop = new QHBoxLayout;
    auto *heroHeading = new QVBoxLayout;
    auto *heroEyebrow = new QLabel(tr("ROMY OUTBOUND NETWORK"), poolHero);
    heroEyebrow->setObjectName(QStringLiteral("eyebrow"));
    auto *heroTitle = new QLabel(tr("Split-tunnel WireGuard pool"), poolHero);
    heroTitle->setObjectName(QStringLiteral("heroTitle"));
    heroHeading->addWidget(heroEyebrow);
    heroHeading->addWidget(heroTitle);
    heroTop->addLayout(heroHeading, 1);

    autoSyncBadge_ = makePill(tr("Auto-sync: checking"), QStringLiteral("pillNeutral"), poolHero);
    poolBadge_ = makePill(tr("Checking routes"), QStringLiteral("pillInfo"), poolHero);
    heroTop->addWidget(autoSyncBadge_, 0, Qt::AlignVCenter);
    heroTop->addWidget(poolBadge_, 0, Qt::AlignVCenter);
    heroLayout->addLayout(heroTop);

    routerSummaryLabel_ = new QLabel(
        tr("Romy will use its installed outbound routes for WebBridge and other network-bound work. Routes remain isolated from the host's default network."),
        poolHero);
    routerSummaryLabel_->setObjectName(QStringLiteral("heroSummary"));
    routerSummaryLabel_->setWordWrap(true);
    heroLayout->addWidget(routerSummaryLabel_);

    auto *heroActions = new QHBoxLayout;
    connectAllButton_ = new QPushButton(tr("⚡  Connect all routes"), poolHero);
    connectAllButton_->setObjectName(QStringLiteral("primaryBtn"));
    connectAllButton_->setMinimumHeight(42);
    connect(connectAllButton_, &QPushButton::clicked, this, &ConnectionsPage::connectOutboundPool);
    importButton_ = new QPushButton(tr("＋  Import WireGuard configs"), poolHero);
    importButton_->setObjectName(QStringLiteral("secondaryBtn"));
    importButton_->setMinimumHeight(42);
    connect(importButton_, &QPushButton::clicked, this, &ConnectionsPage::importWireGuardConfigs);
    heroActions->addWidget(connectAllButton_);
    heroActions->addWidget(importButton_);
    heroActions->addStretch(1);
    heroLayout->addLayout(heroActions);
    root->addWidget(poolHero);

    // Two clear work areas: routes and import on the left; access and profiles on the right.
    auto *columns = new QGridLayout;
    columns->setHorizontalSpacing(16);
    columns->setVerticalSpacing(14);

    auto *leftColumn = new QWidget(content);
    auto *leftLayout = new QVBoxLayout(leftColumn);
    leftLayout->setContentsMargins(0, 0, 0, 0);
    leftLayout->setSpacing(14);

    auto *routesCard = makeCard(leftColumn);
    auto *routesLayout = new QVBoxLayout(routesCard);
    routesLayout->setContentsMargins(16, 14, 16, 16);
    routesLayout->setSpacing(12);
    auto *routesHeader = new QHBoxLayout;
    routesHeader->addWidget(makeSectionTitle(tr("Your outbound routes"), routesCard), 1);
    auto *routesHint = new QLabel(tr("Connect, reconnect, or take down an individual route"), routesCard);
    routesHint->setObjectName(QStringLiteral("mutedText"));
    routesHint->setWordWrap(true);
    routesHeader->addWidget(routesHint, 0, Qt::AlignRight | Qt::AlignVCenter);
    routesLayout->addLayout(routesHeader);

    routeGridHost_ = new QWidget(routesCard);
    routeGrid_ = new QGridLayout(routeGridHost_);
    routeGrid_->setContentsMargins(0, 0, 0, 0);
    routeGrid_->setHorizontalSpacing(10);
    routeGrid_->setVerticalSpacing(10);
    routesLayout->addWidget(routeGridHost_);
    leftLayout->addWidget(routesCard);

    // Multi-file importer is the same workflow as the existing Face interface.
    auto *importCard = makeCard(leftColumn);
    auto *importLayout = new QVBoxLayout(importCard);
    importLayout->setContentsMargins(16, 14, 16, 16);
    importLayout->setSpacing(10);
    auto *importHeader = new QHBoxLayout;
    importHeader->addWidget(makeSectionTitle(tr("Add WireGuard routes"), importCard), 1);
    importHeader->addWidget(makePill(tr("Split-tunnel only"), QStringLiteral("pillPurple"), importCard));
    importLayout->addLayout(importHeader);

    auto *importHint = new QLabel(
        tr("Drop one or more provider .conf files here, or browse for them. Romy stages them as separate romy-wg routes; the inbound wg-admin tunnel is never included."),
        importCard);
    importHint->setObjectName(QStringLiteral("mutedText"));
    importHint->setWordWrap(true);
    importLayout->addWidget(importHint);

    auto *dropZone = new WireGuardDropZone(importCard);
    auto *dropLayout = new QVBoxLayout(dropZone);
    dropLayout->setContentsMargins(14, 12, 14, 12);
    dropLayout->setSpacing(5);
    auto *dropTitle = new QLabel(tr("Drop .conf files here"), dropZone);
    dropTitle->setObjectName(QStringLiteral("dropTitle"));
    dropTitle->setAlignment(Qt::AlignCenter);
    auto *dropSub = new QLabel(tr("or choose files from your computer · up to 16 at a time"), dropZone);
    dropSub->setObjectName(QStringLiteral("mutedText"));
    dropSub->setAlignment(Qt::AlignCenter);
    dropLayout->addStretch(1);
    dropLayout->addWidget(dropTitle);
    dropLayout->addWidget(dropSub);
    dropLayout->addStretch(1);
    dropZone->filesDropped = [this](const QStringList &paths) { queueWireGuardFiles(paths); };
    importLayout->addWidget(dropZone);

    queuedFilesLabel_ = new QLabel(tr("No files selected"), importCard);
    queuedFilesLabel_->setObjectName(QStringLiteral("mutedText"));
    queuedFilesLabel_->setWordWrap(true);
    importLayout->addWidget(queuedFilesLabel_);

    auto *importOptions = new QHBoxLayout;
    replaceExistingCheck_ = new QCheckBox(tr("Replace existing romy-wg routes"), importCard);
    replaceExistingCheck_->setToolTip(tr("Leave unchecked to add new routes without replacing the current pool."));
    replaceExistingCheck_->setChecked(false);
    importOptions->addWidget(replaceExistingCheck_);
    importOptions->addStretch(1);
    clearQueueButton_ = new QPushButton(tr("Clear"), importCard);
    clearQueueButton_->setObjectName(QStringLiteral("secondaryBtn"));
    clearQueueButton_->setEnabled(false);
    stageBatchButton_ = new QPushButton(tr("Stage selected configs"), importCard);
    stageBatchButton_->setObjectName(QStringLiteral("primaryBtn"));
    stageBatchButton_->setEnabled(false);
    importOptions->addWidget(clearQueueButton_);
    importOptions->addWidget(stageBatchButton_);
    importLayout->addLayout(importOptions);
    connect(clearQueueButton_, &QPushButton::clicked, this, &ConnectionsPage::clearQueuedFiles);
    connect(stageBatchButton_, &QPushButton::clicked, this, &ConnectionsPage::stageWireGuardConfigs);
    leftLayout->addWidget(importCard);

    auto *rightColumn = new QWidget(content);
    auto *rightLayout = new QVBoxLayout(rightColumn);
    rightLayout->setContentsMargins(0, 0, 0, 0);
    rightLayout->setSpacing(14);

    // Keep the separate inbound administration interface visually distinct.
    auto *adminCard = makeCard(rightColumn, QStringLiteral("adminCard"));
    auto *adminLayout = new QVBoxLayout(adminCard);
    adminLayout->setContentsMargins(16, 14, 16, 16);
    adminLayout->setSpacing(8);
    auto *adminHeader = new QHBoxLayout;
    adminHeader->addWidget(makeSectionTitle(tr("Administration access"), adminCard), 1);
    adminHeader->addWidget(makePill(tr("INBOUND · wg-admin"), QStringLiteral("pillBlue"), adminCard));
    adminLayout->addLayout(adminHeader);

    adminSummaryLabel_ = new QLabel(tr("Checking wg-admin…"), adminCard);
    adminSummaryLabel_->setObjectName(QStringLiteral("adminSummary"));
    adminSummaryLabel_->setWordWrap(true);
    adminLayout->addWidget(adminSummaryLabel_);

    adminKeyLabel_ = new QLabel(tr("Server public key: checking…"), adminCard);
    adminKeyLabel_->setObjectName(QStringLiteral("mutedText"));
    adminKeyLabel_->setTextInteractionFlags(Qt::TextSelectableByMouse);
    adminKeyLabel_->setWordWrap(true);
    adminLayout->addWidget(adminKeyLabel_);

    adminPeerSummaryLabel_ = new QLabel(tr("Peer status: checking…"), adminCard);
    adminPeerSummaryLabel_->setObjectName(QStringLiteral("mutedText"));
    adminPeerSummaryLabel_->setWordWrap(true);
    adminLayout->addWidget(adminPeerSummaryLabel_);

    adminWarningLabel_ = new QLabel(adminCard);
    adminWarningLabel_->setObjectName(QStringLiteral("inlineWarning"));
    adminWarningLabel_->setWordWrap(true);
    adminWarningLabel_->hide();
    adminLayout->addWidget(adminWarningLabel_);

    adminDetailsToggle_ = new QToolButton(adminCard);
    adminDetailsToggle_->setText(tr("Show peer details"));
    adminDetailsToggle_->setObjectName(QStringLiteral("disclosureButton"));
    adminDetailsToggle_->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    adminDetailsToggle_->setArrowType(Qt::RightArrow);
    adminDetailsToggle_->setCheckable(true);
    adminDetailsToggle_->setChecked(false);
    adminLayout->addWidget(adminDetailsToggle_);

    adminDetailsHost_ = new QWidget(adminCard);
    auto *adminDetailsLayout = new QVBoxLayout(adminDetailsHost_);
    adminDetailsLayout->setContentsMargins(0, 0, 0, 0);
    adminPeerDetails_ = new QPlainTextEdit(adminDetailsHost_);
    adminPeerDetails_->setReadOnly(true);
    adminPeerDetails_->setMinimumHeight(85);
    adminPeerDetails_->setMaximumHeight(170);
    adminDetailsLayout->addWidget(adminPeerDetails_);
    adminDetailsHost_->hide();
    adminLayout->addWidget(adminDetailsHost_);
    connect(adminDetailsToggle_, &QToolButton::toggled, this, [this](bool expanded) {
        adminDetailsHost_->setVisible(expanded);
        adminDetailsToggle_->setArrowType(expanded ? Qt::DownArrow : Qt::RightArrow);
        adminDetailsToggle_->setText(expanded ? tr("Hide peer details") : tr("Show peer details"));
    });
    rightLayout->addWidget(adminCard);

    // Saved profiles are individual cards, not a compressed table.
    auto *profilesCard = makeCard(rightColumn);
    auto *profilesLayout = new QVBoxLayout(profilesCard);
    profilesLayout->setContentsMargins(16, 14, 16, 16);
    profilesLayout->setSpacing(10);
    auto *profilesHeader = new QHBoxLayout;
    profilesHeader->addWidget(makeSectionTitle(tr("Saved routes & proxy profiles"), profilesCard), 1);
    addProfileButton_ = new QPushButton(tr("＋  Add profile"), profilesCard);
    addProfileButton_->setObjectName(QStringLiteral("secondaryBtn"));
    connect(addProfileButton_, &QPushButton::clicked, this, &ConnectionsPage::addCredentialDialog);
    profilesHeader->addWidget(addProfileButton_);
    profilesLayout->addLayout(profilesHeader);

    credentialsHost_ = new QWidget(profilesCard);
    credentialsLayout_ = new QVBoxLayout(credentialsHost_);
    credentialsLayout_->setContentsMargins(0, 0, 0, 0);
    credentialsLayout_->setSpacing(8);
    profilesLayout->addWidget(credentialsHost_);
    rightLayout->addWidget(profilesCard);

    // Host routing details are available on demand and never dominate the page.
    auto *diagnosticsCard = makeCard(rightColumn);
    auto *diagnosticsLayout = new QVBoxLayout(diagnosticsCard);
    diagnosticsLayout->setContentsMargins(16, 12, 16, 12);
    diagnosticsToggle_ = new QToolButton(diagnosticsCard);
    diagnosticsToggle_->setText(tr("Advanced network diagnostics"));
    diagnosticsToggle_->setObjectName(QStringLiteral("disclosureButton"));
    diagnosticsToggle_->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    diagnosticsToggle_->setArrowType(Qt::RightArrow);
    diagnosticsToggle_->setCheckable(true);
    diagnosticsToggle_->setChecked(false);
    diagnosticsLayout->addWidget(diagnosticsToggle_);

    diagnosticsPanel_ = new QWidget(diagnosticsCard);
    auto *diagLayout = new QVBoxLayout(diagnosticsPanel_);
    diagLayout->setContentsMargins(0, 8, 0, 0);
    diagLayout->setSpacing(8);
    hubForwardingLabel_ = new QLabel(tr("IPv4 forwarding: checking…"), diagnosticsPanel_);
    hubForwardingLabel_->setObjectName(QStringLiteral("adminSummary"));
    diagLayout->addWidget(hubForwardingLabel_);
    routeDetails_ = new QPlainTextEdit(diagnosticsPanel_);
    routeDetails_->setReadOnly(true);
    routeDetails_->setMinimumHeight(90);
    routeDetails_->setMaximumHeight(185);
    diagLayout->addWidget(routeDetails_);
    diagnosticsPanel_->hide();
    diagnosticsLayout->addWidget(diagnosticsPanel_);
    connect(diagnosticsToggle_, &QToolButton::toggled, this, &ConnectionsPage::toggleDiagnostics);
    rightLayout->addWidget(diagnosticsCard);

    columns->addWidget(leftColumn, 0, 0);
    columns->addWidget(rightColumn, 0, 1);
    columns->setColumnStretch(0, 3);
    columns->setColumnStretch(1, 2);
    root->addLayout(columns);
    root->addStretch(1);

    scroll->setWidget(content);
    auto *outer = new QVBoxLayout(this);
    outer->setContentsMargins(0, 0, 0, 0);
    outer->addWidget(scroll);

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
                    statusLabel_->setText(tr("Profile saved in Core's encrypted credential vault."));
                    api_->getJson(QStringLiteral("credentials"));
                }
            } else if (endpoint.startsWith(QStringLiteral("credentials/"))) {
                if (endpoint.endsWith(QStringLiteral("/test"))) {
                    statusLabel_->setText(response.value(QStringLiteral("message")).toString(
                        tr("Profile connection test completed.")));
                } else {
                    statusLabel_->setText(tr("Saved profile removed."));
                    api_->getJson(QStringLiteral("credentials"));
                }
            } else if (endpoint == QStringLiteral("network/wireguard/split-tunnel-batch")
                       || endpoint == QStringLiteral("network/wireguard/connect")
                       || endpoint == QStringLiteral("network/wireguard/teardown")) {
                const QString message = response.value(QStringLiteral("message")).toString();
                statusLabel_->setText(message.isEmpty() ? tr("Network operation accepted.") : message);
                if (endpoint.endsWith(QStringLiteral("split-tunnel-batch"))) clearQueuedFiles();
                pollStagedRoutes(5);
                QTimer::singleShot(900, this, &ConnectionsPage::refresh);
            }
        });
        connect(api_, &CoreApiClient::requestFailed, this,
                [this](const QString &endpoint, const QString &message) {
            showFailure(endpoint, message);
        });
    }

    refresh();
}

void ConnectionsPage::refresh()
{
    if (!api_) return;
    statusLabel_->setText(tr("Refreshing live routes and saved profiles…"));
    statusLabel_->setProperty("state", QStringLiteral("info"));
    statusLabel_->style()->unpolish(statusLabel_);
    statusLabel_->style()->polish(statusLabel_);
    refreshButton_->setEnabled(false);
    api_->getJson(QStringLiteral("network/wireguard"));
    api_->getJson(QStringLiteral("network/hub"));
    api_->getJson(QStringLiteral("credentials"));
    QTimer::singleShot(2500, this, [this]() {
        if (refreshButton_) refreshButton_->setEnabled(true);
    });
}

void ConnectionsPage::showWireGuard(const QJsonObject &response)
{
    wireguardResponse_ = response;
    wireguardState_ = response.value(QStringLiteral("wireguard")).toObject();
    interfaces_ = wireguardState_.value(QStringLiteral("interfaces")).toArray();

    int activeSplitCount = 0;
    int managedCount = 0;
    for (const QJsonValue &value : interfaces_) {
        const QJsonObject iface = value.toObject();
        const QString name = iface.value(QStringLiteral("name")).toString();
        if (!isOutboundPoolInterface(name)) continue;
        ++managedCount;
        if (iface.value(QStringLiteral("up")).toBool()
            && !iface.value(QStringLiteral("is_default_route")).toBool()
            && !addressList(iface.value(QStringLiteral("addresses")).toArray()).isEmpty()) {
            ++activeSplitCount;
        }
    }

    const QJsonObject proxy = response.value(QStringLiteral("outbound_proxy")).toObject();
    const bool autoSync = wireguardState_.value(QStringLiteral("auto_sync_active")).toBool();
    const int pending = wireguardState_.value(QStringLiteral("pending_staged")).toInt();

    poolBadge_->setText(tr("%1 of %2 routes active").arg(activeSplitCount).arg(managedCount));
    poolBadge_->setObjectName(activeSplitCount > 0 ? QStringLiteral("pillOk") : QStringLiteral("pillWarn"));
    poolBadge_->style()->unpolish(poolBadge_);
    poolBadge_->style()->polish(poolBadge_);

    autoSyncBadge_->setText(autoSync ? tr("Auto-sync: ON")
                                     : pending > 0 ? tr("%1 staged · sync pending").arg(pending)
                                                   : tr("Auto-sync: manual"));
    autoSyncBadge_->setObjectName(autoSync ? QStringLiteral("pillOk")
                                           : pending > 0 ? QStringLiteral("pillWarn")
                                                         : QStringLiteral("pillNeutral"));
    autoSyncBadge_->style()->unpolish(autoSyncBadge_);
    autoSyncBadge_->style()->polish(autoSyncBadge_);

    if (activeSplitCount >= 2) {
        routerSummaryLabel_->setText(
            tr("%1 split-tunnel routes are online. Romy can rotate outbound requests across the pool while your workstation remains on its normal network.")
                .arg(activeSplitCount));
    } else if (activeSplitCount == 1) {
        routerSummaryLabel_->setText(
            tr("One split-tunnel route is online. Add more provider configs to build a multi-route pool; the host default route remains separate."));
    } else if (managedCount > 0) {
        routerSummaryLabel_->setText(
            tr("Romy has %1 installed outbound route(s), but none are currently online. Connect a route or reconnect the pool to resume outbound network work.")
                .arg(managedCount));
    } else {
        routerSummaryLabel_->setText(
            tr("No Romy outbound routes are installed yet. Import provider WireGuard configs below to create your isolated split-tunnel pool."));
    }

    clearLayout(routeGrid_);
    int cardIndex = 0;
    for (const QJsonValue &value : interfaces_) {
        const QJsonObject iface = value.toObject();
        const QString name = iface.value(QStringLiteral("name")).toString();
        if (!isOutboundPoolInterface(name)) continue;

        const bool up = iface.value(QStringLiteral("up")).toBool();
        const bool hasAddress = !addressList(iface.value(QStringLiteral("addresses")).toArray()).isEmpty();
        const bool active = up && hasAddress && !iface.value(QStringLiteral("is_default_route")).toBool();
        const int row = cardIndex / 2;
        const int column = cardIndex % 2;
        ++cardIndex;

        auto *routeCard = makeCard(routeGridHost_, QStringLiteral("routeCard"));
        auto *cardLayout = new QVBoxLayout(routeCard);
        cardLayout->setContentsMargins(13, 12, 13, 12);
        cardLayout->setSpacing(8);

        auto *top = new QHBoxLayout;
        auto *nameLabel = new QLabel(name, routeCard);
        nameLabel->setObjectName(QStringLiteral("routeName"));
        top->addWidget(nameLabel, 1);
        top->addWidget(makePill(active ? tr("ONLINE") : up ? tr("CHECK ADDRESS") : tr("OFFLINE"),
                                active ? QStringLiteral("pillOk") : QStringLiteral("pillWarn"),
                                routeCard));
        cardLayout->addLayout(top);

        QString profileName;
        QString providerName;
        for (const QJsonValue &profileValue : credentials_) {
            const QJsonObject profile = profileValue.toObject();
            if (profile.value(QStringLiteral("kind")).toString() == QStringLiteral("wireguard_iface")
                && profile.value(QStringLiteral("endpoint")).toString() == name) {
                profileName = profile.value(QStringLiteral("name")).toString();
                providerName = profile.value(QStringLiteral("provider")).toString();
                break;
            }
        }
        auto *profileLabel = new QLabel(
            profileName.isEmpty()
                ? tr("Outbound split-tunnel · no saved profile name")
                : tr("%1 · %2").arg(providerName, profileName),
            routeCard);
        profileLabel->setObjectName(QStringLiteral("mutedText"));
        profileLabel->setWordWrap(true);
        cardLayout->addWidget(profileLabel);

        auto *detail = new QLabel(
            tr("%1\nMTU %2")
                .arg(joinAddresses(iface.value(QStringLiteral("addresses")).toArray()))
                .arg(iface.value(QStringLiteral("mtu")).toInt() > 0
                         ? QString::number(iface.value(QStringLiteral("mtu")).toInt())
                         : QStringLiteral("—")),
            routeCard);
        detail->setObjectName(QStringLiteral("routeDetail"));
        detail->setWordWrap(true);
        cardLayout->addWidget(detail);

        auto *actions = new QHBoxLayout;
        auto *connectButton = new QPushButton(active ? tr("↻  Reconnect") : tr("⚡  Connect"), routeCard);
        connectButton->setObjectName(active ? QStringLiteral("secondaryBtn") : QStringLiteral("primaryBtn"));
        auto *teardownButton = new QPushButton(tr("Take down"), routeCard);
        teardownButton->setObjectName(QStringLiteral("dangerTextBtn"));
        actions->addWidget(connectButton, 1);
        actions->addWidget(teardownButton);
        cardLayout->addLayout(actions);
        connect(connectButton, &QPushButton::clicked, this,
                [this, name, connectButton]() { connectInterface(name, connectButton); });
        connect(teardownButton, &QPushButton::clicked, this,
                [this, name]() { teardownInterface(name); });

        routeGrid_->addWidget(routeCard, row, column);
    }

    if (cardIndex == 0) {
        auto *emptyCard = makeCard(routeGridHost_, QStringLiteral("emptyStateCard"));
        auto *emptyLayout = new QVBoxLayout(emptyCard);
        emptyLayout->setContentsMargins(18, 18, 18, 18);
        auto *emptyTitle = new QLabel(tr("Your route pool is ready to be built"), emptyCard);
        emptyTitle->setObjectName(QStringLiteral("routeName"));
        auto *emptyText = new QLabel(
            tr("Import your provider .conf files. Romy will stage each route separately and keep wg-admin isolated."),
            emptyCard);
        emptyText->setObjectName(QStringLiteral("mutedText"));
        emptyText->setWordWrap(true);
        emptyLayout->addWidget(emptyTitle);
        emptyLayout->addWidget(emptyText);
        routeGrid_->addWidget(emptyCard, 0, 0, 1, 2);
    }

    const QString syncNote = wireguardState_.value(QStringLiteral("last_sync_note")).toString();
    if (pending > 0) {
        statusLabel_->setText(syncNote.isEmpty()
            ? tr("%1 route(s) staged; waiting for wg-sync to activate them…").arg(pending)
            : tr("Routes staged: %1").arg(syncNote));
    }

    if (!credentials_.isEmpty() && !rebuildingCards_) {
        rebuildingCards_ = true;
        showCredentials(QJsonObject{{QStringLiteral("credentials"), credentials_}});
        rebuildingCards_ = false;
    }
}

void ConnectionsPage::showHub(const QJsonObject &response)
{
    hubState_ = response.value(QStringLiteral("hub")).toObject();
    const QJsonObject admin = hubState_.value(QStringLiteral("admin_wireguard")).toObject();
    const QJsonObject iface = admin.value(QStringLiteral("interface")).toObject();
    const bool present = admin.value(QStringLiteral("present")).toBool();
    const bool up = iface.value(QStringLiteral("up")).toBool();
    const QStringList addresses = addressList(iface.value(QStringLiteral("addresses")).toArray());
    const int mtu = iface.value(QStringLiteral("mtu")).toInt();
    const int port = admin.value(QStringLiteral("listen_port")).toInt();
    const bool detailsAvailable = admin.value(QStringLiteral("details_available")).toBool();
    const QString adminDetailsNote = admin.value(QStringLiteral("details_note")).toString();

    if (present) {
        adminSummaryLabel_->setText(
            tr("%1  ·  %2  ·  MTU %3%4")
                .arg(up ? tr("wg-admin is UP") : tr("wg-admin is DOWN"))
                .arg(addresses.isEmpty() ? tr("No interface address") : addresses.join(QStringLiteral(", ")))
                .arg(mtu > 0 ? QString::number(mtu) : QStringLiteral("—"))
                .arg(port > 0 ? tr("  ·  Listen port %1").arg(port) : QString()));
        adminSummaryLabel_->setObjectName(up ? QStringLiteral("statusGoodText")
                                             : QStringLiteral("statusWarnText"));
    } else {
        adminSummaryLabel_->setText(tr("wg-admin is not installed on this host."));
        adminSummaryLabel_->setObjectName(QStringLiteral("statusWarnText"));
    }
    adminSummaryLabel_->style()->unpolish(adminSummaryLabel_);
    adminSummaryLabel_->style()->polish(adminSummaryLabel_);

    const QString publicKey = admin.value(QStringLiteral("public_key")).toString();
    adminKeyLabel_->setText(publicKey.isEmpty()
        ? tr("Server public key is not readable by the Core service account.")
        : tr("Server public key: %1").arg(publicKey));

    const QJsonArray peers = admin.value(QStringLiteral("peers")).toArray();
    adminPeerSummaryLabel_->setText(
        detailsAvailable
            ? tr("%1 configured peer(s) · details available").arg(peers.size())
            : tr("%1 configured peer(s) · detailed status unavailable").arg(peers.size()));
    adminDetailsToggle_->setEnabled(detailsAvailable);
    if (!detailsAvailable) {
        adminDetailsToggle_->setChecked(false);
        adminDetailsHost_->hide();
        adminDetailsToggle_->setArrowType(Qt::RightArrow);
        adminDetailsToggle_->setText(tr("Peer details unavailable"));
        adminWarningLabel_->setText(
            up
                ? tr("The administration tunnel is connected. Romy Core cannot read peer details with its current service permissions; the tunnel itself is still UP.")
                : tr("The administration tunnel status is visible, but Romy Core cannot read peer details with its current service permissions."));
        adminWarningLabel_->show();
        // Keep the raw helper output in Advanced diagnostics, not in the
        // everyday administration status card.
    } else {
        adminWarningLabel_->hide();
        adminDetailsToggle_->setText(adminDetailsToggle_->isChecked()
            ? tr("Hide peer details") : tr("Show peer details"));
        adminDetailsToggle_->setArrowType(adminDetailsToggle_->isChecked()
            ? Qt::DownArrow : Qt::RightArrow);
        QStringList lines;
        for (const QJsonValue &value : peers) {
            const QJsonObject peer = value.toObject();
            lines.append(tr("Peer %1").arg(peer.value(QStringLiteral("public_key")).toString()));
            lines.append(tr("Endpoint: %1").arg(peer.value(QStringLiteral("endpoint")).toString(tr("—"))));
            lines.append(tr("Allowed IPs: %1").arg(peer.value(QStringLiteral("allowed_ips")).toString(tr("—"))));
            lines.append(tr("Latest handshake: %1").arg(peer.value(QStringLiteral("latest_handshake")).toString(tr("—"))));
            lines.append(tr("Transfer: %1").arg(peer.value(QStringLiteral("transfer")).toString(tr("—"))));
            lines.append(QString());
        }
        adminPeerDetails_->setPlainText(lines.join(QLatin1Char('\n')));
    }

    const bool forwarding = hubState_.value(QStringLiteral("ipv4_forwarding")).toBool();
    hubForwardingLabel_->setText(forwarding
        ? tr("IPv4 forwarding is enabled")
        : tr("IPv4 forwarding is disabled"));
    hubForwardingLabel_->setObjectName(forwarding ? QStringLiteral("statusGoodText")
                                                  : QStringLiteral("statusWarnText"));
    hubForwardingLabel_->style()->unpolish(hubForwardingLabel_);
    hubForwardingLabel_->style()->polish(hubForwardingLabel_);

    QStringList lines;
    lines << tr("IPv4 routes:");
    for (const QJsonValue &value : hubState_.value(QStringLiteral("ipv4_routes")).toArray()) {
        lines << QStringLiteral("  ") + value.toString();
    }
    lines << QString() << tr("IPv4 policy rules:");
    for (const QJsonValue &value : hubState_.value(QStringLiteral("ipv4_rules")).toArray()) {
        lines << QStringLiteral("  ") + value.toString();
    }
    for (const QJsonValue &value : hubState_.value(QStringLiteral("notes")).toArray()) {
        lines << QString() << tr("Note: ") + value.toString();
    }
    if (!adminDetailsNote.isEmpty()) {
        lines << QString() << tr("wg-admin peer-detail note: ") + adminDetailsNote;
    }
    routeDetails_->setPlainText(lines.join(QLatin1Char('\n')));
}

void ConnectionsPage::showCredentials(const QJsonObject &response)
{
    credentials_ = response.value(QStringLiteral("credentials")).toArray();
    clearLayout(credentialsLayout_);

    if (credentials_.isEmpty()) {
        auto *empty = new QLabel(tr("No saved profiles yet. Add a named provider route or proxy profile here. Imported WireGuard interfaces can also be used directly by Romy's outbound pool."), credentialsHost_);
        empty->setObjectName(QStringLiteral("mutedText"));
        empty->setWordWrap(true);
        credentialsLayout_->addWidget(empty);
        statusLabel_->setText(tr("Network status refreshed. No saved profiles yet."));
        statusLabel_->setProperty("state", QStringLiteral("info"));
        statusLabel_->style()->unpolish(statusLabel_);
        statusLabel_->style()->polish(statusLabel_);
        return;
    }

    for (const QJsonValue &value : credentials_) {
        const QJsonObject profile = value.toObject();
        const QString id = profile.value(QStringLiteral("id")).toString();
        const QString name = profile.value(QStringLiteral("name")).toString(tr("Unnamed profile"));
        const QString provider = profile.value(QStringLiteral("provider")).toString(tr("Custom"));
        const QString kind = profile.value(QStringLiteral("kind")).toString();
        const QString endpoint = profile.value(QStringLiteral("endpoint")).toString();
        const bool hasSecret = profile.value(QStringLiteral("has_secret")).toBool();
        const bool isWireGuard = kind == QStringLiteral("wireguard_iface");

        auto *card = makeCard(credentialsHost_, QStringLiteral("profileCard"));
        auto *layout = new QVBoxLayout(card);
        layout->setContentsMargins(12, 10, 12, 10);
        layout->setSpacing(6);

        auto *top = new QHBoxLayout;
        auto *title = new QLabel(name, card);
        title->setObjectName(QStringLiteral("profileTitle"));
        top->addWidget(title, 1);
        top->addWidget(makePill(provider, QStringLiteral("pillPurple"), card));
        top->addWidget(makePill(providerKindLabel(kind), QStringLiteral("pillInfo"), card));
        if (isWireGuard) {
            const QJsonObject live = [&]() {
                for (const QJsonValue &ifaceValue : interfaces_) {
                    const QJsonObject iface = ifaceValue.toObject();
                    if (iface.value(QStringLiteral("name")).toString() == endpoint) return iface;
                }
                return QJsonObject{};
            }();
            const bool liveUp = live.value(QStringLiteral("up")).toBool()
                && !addressList(live.value(QStringLiteral("addresses")).toArray()).isEmpty()
                && !live.value(QStringLiteral("is_default_route")).toBool();
            top->addWidget(makePill(liveUp ? tr("TUNNEL UP") : tr("TUNNEL DOWN"),
                                    liveUp ? QStringLiteral("pillOk") : QStringLiteral("pillWarn"), card));
        } else {
            top->addWidget(makePill(hasSecret ? tr("SECRET ENCRYPTED") : tr("NO SECRET"),
                                    hasSecret ? QStringLiteral("pillOk") : QStringLiteral("pillNeutral"), card));
        }
        layout->addLayout(top);

        QString detailText = endpoint;
        if (isWireGuard) {
            const QString dns = profile.value(QStringLiteral("tunnel_dns")).toString();
            detailText += dns.isEmpty() ? tr("  ·  DNS from tunnel") : tr("  ·  tunnel DNS %1").arg(dns);
            detailText += tr("  ·  fail-closed");
        } else if (!profile.value(QStringLiteral("username")).toString().isEmpty()) {
            detailText += tr("  ·  user %1").arg(profile.value(QStringLiteral("username")).toString());
        }
        auto *detail = new QLabel(detailText, card);
        detail->setObjectName(QStringLiteral("mutedText"));
        detail->setWordWrap(true);
        layout->addWidget(detail);

        auto *actions = new QHBoxLayout;
        if (isWireGuard && isOutboundPoolInterface(endpoint)) {
            auto *connectButton = new QPushButton(tr("Connect route"), card);
            connectButton->setObjectName(QStringLiteral("secondaryBtn"));
            connect(connectButton, &QPushButton::clicked, this,
                    [this, endpoint, connectButton]() { connectInterface(endpoint, connectButton); });
            actions->addWidget(connectButton);
        }
        auto *test = new QPushButton(tr("Test connection"), card);
        test->setObjectName(QStringLiteral("secondaryBtn"));
        connect(test, &QPushButton::clicked, this, [this, id, test]() {
            test->setEnabled(false);
            test->setText(tr("Testing…"));
            api_->postJson(QStringLiteral("credentials/%1/test").arg(id), QJsonObject{});
            const QPointer<QPushButton> safeTest(test);
            QTimer::singleShot(20000, this, [safeTest]() {
                if (safeTest) {
                    safeTest->setEnabled(true);
                    safeTest->setText(QObject::tr("Test connection"));
                }
            });
        });
        auto *remove = new QPushButton(tr("Remove"), card);
        remove->setObjectName(QStringLiteral("dangerTextBtn"));
        connect(remove, &QPushButton::clicked, this, [this, id, name]() {
            const auto answer = QMessageBox::question(
                this, tr("Remove saved profile"),
                tr("Remove “%1” from the encrypted credential vault? This does not tear down a live WireGuard interface.").arg(name),
                QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
            if (answer == QMessageBox::Yes) api_->deleteJson(QStringLiteral("credentials/%1").arg(id));
        });
        actions->addWidget(test);
        actions->addStretch(1);
        actions->addWidget(remove);
        layout->addLayout(actions);
        credentialsLayout_->addWidget(card);
    }
    // WireGuard and credential responses can arrive in either order. Repaint
    // route cards after profiles load so their names/providers are never stale.
    if (!wireguardResponse_.isEmpty() && !rebuildingCards_) {
        rebuildingCards_ = true;
        showWireGuard(wireguardResponse_);
        rebuildingCards_ = false;
    }
    if (wireguardState_.value(QStringLiteral("pending_staged")).toInt() == 0) {
        statusLabel_->setText(tr("Connections and saved profiles are up to date."));
        statusLabel_->setProperty("state", QStringLiteral("info"));
        statusLabel_->style()->unpolish(statusLabel_);
        statusLabel_->style()->polish(statusLabel_);
    }
}

void ConnectionsPage::showFailure(const QString &endpoint, const QString &message)
{
    if (endpoint.startsWith(QStringLiteral("network/"))
        || endpoint.startsWith(QStringLiteral("credentials"))) {
        statusLabel_->setText(tr("%1 — %2").arg(endpoint, message));
        statusLabel_->setProperty("state", QStringLiteral("error"));
        statusLabel_->style()->unpolish(statusLabel_);
        statusLabel_->style()->polish(statusLabel_);
    }
}

void ConnectionsPage::importWireGuardConfigs()
{
    const QStringList paths = QFileDialog::getOpenFileNames(
        this, tr("Choose WireGuard provider configs"), QDir::homePath(),
        tr("WireGuard config files (*.conf *.txt)"));
    queueWireGuardFiles(paths);
}

void ConnectionsPage::queueWireGuardFiles(const QStringList &paths)
{
    if (paths.isEmpty()) return;
    QStringList merged = queuedConfigPaths_;
    for (const QString &path : paths) {
        const QString suffix = QFileInfo(path).suffix().toLower();
        if (suffix != QStringLiteral("conf") && suffix != QStringLiteral("txt")) continue;
        if (!merged.contains(path)) merged.append(path);
    }
    if (merged.size() > 16) {
        QMessageBox::warning(this, tr("Too many WireGuard configs"),
                             tr("Romy can stage up to 16 configuration files in one batch."));
        return;
    }
    queuedConfigPaths_ = merged;
    QStringList names;
    for (const QString &path : queuedConfigPaths_) names.append(QFileInfo(path).fileName());
    queuedFilesLabel_->setText(queuedConfigPaths_.isEmpty()
        ? tr("No files selected")
        : tr("%1 selected: %2").arg(queuedConfigPaths_.size()).arg(names.join(QStringLiteral(", "))));
    clearQueueButton_->setEnabled(!queuedConfigPaths_.isEmpty());
    stageBatchButton_->setEnabled(!queuedConfigPaths_.isEmpty());
}

void ConnectionsPage::clearQueuedFiles()
{
    queuedConfigPaths_.clear();
    queuedFilesLabel_->setText(tr("No files selected"));
    clearQueueButton_->setEnabled(false);
    stageBatchButton_->setEnabled(false);
}

void ConnectionsPage::stageWireGuardConfigs()
{
    if (!api_ || queuedConfigPaths_.isEmpty()) return;
    QJsonArray files;
    for (const QString &path : queuedConfigPaths_) {
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly | QIODevice::Text)) {
            QMessageBox::warning(this, tr("Cannot read config"),
                                 tr("%1\n%2").arg(QFileInfo(path).fileName(), file.errorString()));
            return;
        }
        files.append(QJsonObject{
            {QStringLiteral("filename"), QFileInfo(path).fileName()},
            {QStringLiteral("raw_config"), QString::fromUtf8(file.readAll())}
        });
    }

    stageBatchButton_->setEnabled(false);
    stageBatchButton_->setText(tr("Validating and staging…"));
    api_->postJson(QStringLiteral("network/wireguard/split-tunnel-batch"),
                   QJsonObject{
                       {QStringLiteral("files"), files},
                       {QStringLiteral("replace_existing"), replaceExistingCheck_->isChecked()}
                   });
    QTimer::singleShot(30000, this, [this]() {
        if (stageBatchButton_) {
            stageBatchButton_->setEnabled(!queuedConfigPaths_.isEmpty());
            stageBatchButton_->setText(tr("Stage selected configs"));
        }
    });
}

void ConnectionsPage::connectOutboundPool()
{
    const auto answer = QMessageBox::question(
        this, tr("Connect all outbound routes"),
        tr("Reconnect all installed Romy-managed romy-wg routes? The separate wg-admin administration tunnel and the host's normal default route are not changed."),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) return;
    connectAllButton_->setEnabled(false);
    connectAllButton_->setText(tr("Connecting routes…"));
    statusLabel_->setText(tr("Reconnecting the Romy outbound pool…"));
    api_->postJson(QStringLiteral("network/wireguard/connect"),
                   QJsonObject{{QStringLiteral("all"), true}});
    QTimer::singleShot(15000, this, [this]() {
        if (connectAllButton_) {
            connectAllButton_->setEnabled(true);
            connectAllButton_->setText(tr("⚡  Connect all routes"));
        }
    });
}

void ConnectionsPage::connectInterface(const QString &name, QPushButton *button)
{
    if (!api_ || name.isEmpty()) return;
    if (button) {
        button->setEnabled(false);
        button->setText(tr("Connecting…"));
    }
    statusLabel_->setText(tr("Connecting %1…").arg(name));
    api_->postJson(QStringLiteral("network/wireguard/connect"),
                   QJsonObject{{QStringLiteral("interface"), name}});
    const QPointer<QPushButton> safeButton(button);
    QTimer::singleShot(15000, this, [safeButton]() {
        if (safeButton) safeButton->setEnabled(true);
    });
}

void ConnectionsPage::teardownInterface(const QString &name)
{
    if (!isOutboundPoolInterface(name)) return;
    const auto answer = QMessageBox::question(
        this, tr("Take down outbound route"),
        tr("Take down %1? This affects only that Romy-managed outbound route. wg-admin is separate and will not be touched.").arg(name),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) return;
    statusLabel_->setText(tr("Taking down %1…").arg(name));
    api_->postJson(QStringLiteral("network/wireguard/teardown"),
                   QJsonObject{{QStringLiteral("interface"), name}});
}

void ConnectionsPage::addCredentialDialog()
{
    QDialog dialog(this);
    dialog.setWindowTitle(tr("Add an outbound route or proxy"));
    dialog.setMinimumWidth(560);
    auto *root = new QVBoxLayout(&dialog);
    auto *intro = new QLabel(
        tr("Save a named profile for Romy's outbound requests. Provider secrets are encrypted by Core and are never displayed again."),
        &dialog);
    intro->setObjectName(QStringLiteral("mutedText"));
    intro->setWordWrap(true);
    root->addWidget(intro);

    auto *form = new QFormLayout;
    auto *preset = new QComboBox(&dialog);
    preset->addItem(tr("hide.me WireGuard interface"), QStringLiteral("hideme_wg"));
    preset->addItem(tr("Custom WireGuard interface"), QStringLiteral("custom_wg"));
    preset->addItem(tr("hide.me SOCKS5 proxy"), QStringLiteral("hideme_socks5"));
    preset->addItem(tr("hide.me HTTP proxy"), QStringLiteral("hideme_http"));
    preset->addItem(tr("Custom SOCKS5 proxy"), QStringLiteral("custom_socks5"));
    preset->addItem(tr("Custom HTTP proxy"), QStringLiteral("custom_http"));

    auto *name = new QLineEdit(&dialog);
    auto *endpoint = new QLineEdit(&dialog);
    auto *dns = new QLineEdit(&dialog);
    auto *username = new QLineEdit(&dialog);
    auto *secret = new QLineEdit(&dialog);
    secret->setEchoMode(QLineEdit::Password);
    secret->setPlaceholderText(tr("Encrypted at rest by Core"));
    auto *endpointLabel = new QLabel(tr("Interface name"), &dialog);
    auto *dnsLabel = new QLabel(tr("In-tunnel DNS (optional)"), &dialog);
    auto *usernameLabel = new QLabel(tr("Proxy username (optional)"), &dialog);
    auto *secretLabel = new QLabel(tr("Proxy password / token"), &dialog);

    form->addRow(tr("Provider preset"), preset);
    form->addRow(tr("Profile name"), name);
    form->addRow(endpointLabel, endpoint);
    form->addRow(dnsLabel, dns);
    form->addRow(usernameLabel, username);
    form->addRow(secretLabel, secret);
    root->addLayout(form);

    auto *hint = new QLabel(&dialog);
    hint->setObjectName(QStringLiteral("mutedText"));
    hint->setWordWrap(true);
    root->addWidget(hint);

    auto updatePreset = [=]() {
        const QString value = preset->currentData().toString();
        const bool wireguard = value.endsWith(QStringLiteral("_wg"));
        const bool socks = value.endsWith(QStringLiteral("_socks5"));
        const bool http = value.endsWith(QStringLiteral("_http"));
        const bool custom = value.startsWith(QStringLiteral("custom_"));
        const bool proxy = !wireguard;

        if (name->text().isEmpty() || name->property("presetDefault").toBool()) {
            if (value == QStringLiteral("hideme_wg")) name->setText(tr("hide.me WireGuard"));
            else if (value == QStringLiteral("custom_wg")) name->setText(tr("Custom WireGuard"));
            else if (value == QStringLiteral("hideme_socks5")) name->setText(tr("hide.me SOCKS5"));
            else if (value == QStringLiteral("hideme_http")) name->setText(tr("hide.me HTTP Proxy"));
            else if (value == QStringLiteral("custom_socks5")) name->setText(tr("Custom SOCKS5"));
            else name->setText(tr("Custom HTTP Proxy"));
            name->setProperty("presetDefault", true);
        }
        if (wireguard) {
            endpointLabel->setText(tr("WireGuard interface"));
            endpoint->setPlaceholderText(tr("romy-wgN"));
            if (value == QStringLiteral("hideme_wg")) {
                int next = 0;
                QSet<QString> used;
                for (const QJsonValue &v : interfaces_) used.insert(v.toObject().value(QStringLiteral("name")).toString());
                for (const QJsonValue &v : credentials_) used.insert(v.toObject().value(QStringLiteral("endpoint")).toString());
                while (used.contains(QStringLiteral("romy-wg%1").arg(next)) && next < 20) ++next;
                endpoint->setText(QStringLiteral("romy-wg%1").arg(next));
            } else if (!endpoint->text().startsWith(QStringLiteral("romy-wg"))) {
                endpoint->clear();
            }
        } else {
            endpointLabel->setText(tr("Proxy endpoint"));
            endpoint->setPlaceholderText(socks ? tr("socks.example.com:1080") : tr("proxy.example.com:8080"));
            if (value == QStringLiteral("hideme_socks5")) endpoint->setText(QStringLiteral("socks.hide.me:1080"));
            else if (value == QStringLiteral("hideme_http")) endpoint->setText(QStringLiteral("proxy.hide.me:8080"));
            else if (endpoint->text().contains(QStringLiteral("hide.me"))) endpoint->clear();
        }
        dns->setVisible(wireguard);
        dnsLabel->setVisible(wireguard);
        username->setVisible(proxy);
        usernameLabel->setVisible(proxy);
        secret->setVisible(proxy);
        secretLabel->setVisible(proxy);
        hint->setText(wireguard
            ? tr("WireGuard profiles are restricted to Romy-managed romy-wgN outbound interfaces. The inbound wg-admin interface is never accepted.")
            : custom
                ? tr("Proxy credentials are stored in Core's encrypted vault. The proxy is used only when a task selects this profile.")
                : tr("hide.me proxy endpoints require the corresponding hide.me subscription and may require an active VPN tunnel."));
    };
    connect(preset, &QComboBox::currentTextChanged, &dialog, [updatePreset](const QString &) { updatePreset(); });
    updatePreset();
    connect(name, &QLineEdit::textEdited, &dialog, [name]() { name->setProperty("presetDefault", false); });

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Save | QDialogButtonBox::Cancel, &dialog);
    root->addWidget(buttons);
    connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
    connect(buttons, &QDialogButtonBox::accepted, &dialog, [&]() {
        const QString profileName = name->text().trimmed();
        const QString endpointValue = endpoint->text().trimmed();
        if (profileName.isEmpty() || endpointValue.isEmpty()) {
            QMessageBox::warning(&dialog, tr("Missing information"),
                                 tr("Enter a profile name and endpoint/interface."));
            return;
        }
        const QString value = preset->currentData().toString();
        const bool wireguard = value.endsWith(QStringLiteral("_wg"));
        const bool custom = value.startsWith(QStringLiteral("custom_"));
        if (wireguard && !isOutboundPoolInterface(endpointValue)) {
            QMessageBox::warning(&dialog, tr("Invalid outbound interface"),
                                 tr("Only romy-wgN interfaces can be saved as outbound profiles. wg-admin is reserved for administration."));
            return;
        }

        const QString kind = wireguard ? QStringLiteral("wireguard_iface")
            : value.endsWith(QStringLiteral("_socks5")) ? QStringLiteral("socks5_proxy")
                                                        : QStringLiteral("http_proxy");
        const QString provider = custom ? QStringLiteral("custom") : QStringLiteral("hide.me");
        const QJsonObject payload{
            {QStringLiteral("name"), profileName},
            {QStringLiteral("provider"), provider},
            {QStringLiteral("kind"), kind},
            {QStringLiteral("endpoint"), endpointValue},
            {QStringLiteral("tunnel_dns"), wireguard ? dns->text().trimmed() : QString()},
            {QStringLiteral("username"), wireguard ? QString() : username->text().trimmed()},
            {QStringLiteral("secret"), wireguard ? QString() : secret->text()}
        };
        api_->postJson(QStringLiteral("credentials"), payload);
        statusLabel_->setText(tr("Saving profile to Core's encrypted vault…"));
        dialog.accept();
    });
    dialog.exec();
}

void ConnectionsPage::toggleDiagnostics()
{
    const bool expanded = diagnosticsToggle_->isChecked();
    diagnosticsPanel_->setVisible(expanded);
    diagnosticsToggle_->setArrowType(expanded ? Qt::DownArrow : Qt::RightArrow);
}

void ConnectionsPage::pollStagedRoutes(int remaining)
{
    if (remaining <= 0 || !api_) return;
    QTimer::singleShot(1200, this, [this, remaining]() {
        if (!api_) return;
        api_->getJson(QStringLiteral("network/wireguard"));
        QTimer::singleShot(1200, this, [this, remaining]() {
            if (wireguardState_.value(QStringLiteral("pending_staged")).toInt() > 0) {
                pollStagedRoutes(remaining - 1);
            }
        });
    });
}

