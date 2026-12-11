#include "main_window.h"
#include "assignments_page.h"
#include "catalog_page.h"
#include "home_page.h"
#include "imports_page.h"
#include "installer_wizard.h"
#include "memory_page.h"
#include "pipelines_page.h"
#include "runtime_page.h"

#include <QCheckBox>
#include <QComboBox>
#include <QDateTime>
#include <QDesktopServices>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFileDialog>
#include <QFont>
#include <QFormLayout>
#include <QFrame>
#include <QGroupBox>
#include <QGridLayout>
#include <QHeaderView>
#include <QHBoxLayout>
#include <QIcon>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QListWidget>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QRegularExpression>
#include <QRegularExpressionValidator>
#include <QScrollArea>
#include <QSizePolicy>
#include <QSplitter>
#include <QStackedWidget>
#include <QSettings>
#include <QStatusBar>
#include <QTabWidget>
#include <QTableWidget>
#include <QTableWidgetItem>
#include <QTimer>
#include <QVBoxLayout>
#include <QWidget>
#include <QUrlQuery>

namespace {

QString formatBytes(double bytes)
{
    if (bytes <= 0.0) {
        return QStringLiteral("—");
    }

    constexpr double gib = 1024.0 * 1024.0 * 1024.0;
    return QStringLiteral("%1 GiB").arg(bytes / gib, 0, 'f', 1);
}

QTableWidgetItem *cell(const QString &value)
{
    auto *item = new QTableWidgetItem(value);
    item->setFlags(item->flags() & ~Qt::ItemIsEditable);
    return item;
}

void configureTable(QTableWidget *table, const QStringList &headers)
{
    table->setColumnCount(headers.size());
    table->setHorizontalHeaderLabels(headers);
    table->setSelectionBehavior(QAbstractItemView::SelectRows);
    table->setSelectionMode(QAbstractItemView::SingleSelection);
    table->setEditTriggers(QAbstractItemView::NoEditTriggers);
    table->setAlternatingRowColors(true);
    table->verticalHeader()->setVisible(false);
    table->horizontalHeader()->setStretchLastSection(true);
}

} // namespace

MainWindow::MainWindow(QWidget *parent)
    : QMainWindow(parent)
{
    setWindowTitle(tr("Romy Manager"));
    setMinimumSize(1020, 680);
    resize(1260, 820);

    applyTheme();
    buildUi();
    loadSettings();

    connect(checkConnectionButton_, &QPushButton::clicked,
            this, &MainWindow::checkCoreConnection);
    connect(&apiClient_, &CoreApiClient::requestSucceeded,
            this, &MainWindow::handleApiResponse);
    connect(&apiClient_, &CoreApiClient::requestFailed,
            this, &MainWindow::handleApiFailure);

    connect(navList_, &QListWidget::currentRowChanged, this, [this](int row) {
        if (row < 0) {
            return;
        }
        navigateTo(row);
    });

    connect(homePage_, &HomePage::openSetupWizardRequested, this, &MainWindow::openEnvironmentInstaller);
    connect(homePage_, &HomePage::openCatalogRequested, this, [this]() {
        if (navList_) navList_->setCurrentRow(2);
    });
    connect(homePage_, &HomePage::openPipelinesRequested, this, [this]() {
        if (navList_) navList_->setCurrentRow(1);
    });
    connect(homePage_, &HomePage::openImportsRequested, this, [this]() {
        if (navList_) navList_->setCurrentRow(4);
    });
    connect(homePage_, &HomePage::openStorageRequested, this, [this]() {
        if (navList_) navList_->setCurrentRow(5);
    });
    connect(homePage_, &HomePage::openAdvancedRuntimeRequested, this, [this]() {
        if (navList_) navList_->setCurrentRow(6);
        if (pages_) pages_->setCurrentIndex(4);
    });
    connect(homePage_, &HomePage::setupWizardCompleted, this, [this]() {
        refreshOverview();
        refreshStorage();
    });
    connect(pipelinesPage_, &PipelinesPage::openCatalogRequested, this, [this]() {
        if (navList_) navList_->setCurrentRow(2);
    });

    connect(pages_, &QTabWidget::currentChanged, this, [this](int index) {
        if (!connectionStateLabel_
            || connectionStateLabel_->text() != tr("Connected")) {
            return;
        }
        if (index == 1) {
            apiClient_.getJson(QStringLiteral("providers"));
            apiClient_.getJson(QStringLiteral("connector-types"));
            apiClient_.getJson(QStringLiteral("backends"));
            apiClient_.getJson(QStringLiteral("connectors"));
            apiClient_.getJson(QStringLiteral("runtime"));
            if (modelJobsTimer_) {
                modelJobsTimer_->stop();
            }
        } else if (index == 2) {
            refreshModels();
            if (modelJobsTimer_) {
                modelJobsTimer_->start();
            }
        } else if (index == 3) {
            if (modelJobsTimer_) {
                modelJobsTimer_->stop();
            }
            if (assignmentsPage_) {
                assignmentsPage_->refresh();
            }
        } else if (index == 4) {
            if (modelJobsTimer_) {
                modelJobsTimer_->stop();
            }
            if (runtimePage_) {
                runtimePage_->refresh();
            }
        } else if (modelJobsTimer_) {
            modelJobsTimer_->stop();
        }
    });

    modelJobsTimer_ = new QTimer(this);
    modelJobsTimer_->setInterval(2500);
    connect(modelJobsTimer_, &QTimer::timeout,
            this, &MainWindow::refreshModelJobs);

    navList_->setCurrentRow(0);
    statusBar()->showMessage(tr("Ready"));
    QTimer::singleShot(0, this, &MainWindow::checkCoreConnection);
}

void MainWindow::applyTheme()
{
    setStyleSheet(QStringLiteral(
        "QMainWindow, QWidget { background-color: #0b1120; color: #e2e8f0; font-size: 13px; }"
        "QFrame#sidebar { background-color: #0f172a; border-right: 1px solid #1e293b; }"
        "QLabel#brandTitle { font-size: 17px; font-weight: 700; color: #f8fafc; }"
        "QLabel#brandSub { font-size: 11px; color: #94a3b8; }"
        "QLabel#heroTitle { font-size: 16px; font-weight: 700; color: #38bdf8; }"
        "QListWidget#navList { background: transparent; border: none; outline: none; padding: 4px; }"
        "QListWidget#navList::item { padding: 10px 12px; margin: 2px 0; border-radius: 8px; color: #cbd5e1; font-weight: 600; }"
        "QListWidget#navList::item:hover { background-color: #1e293b; color: #f8fafc; }"
        "QListWidget#navList::item:selected { background-color: rgba(56, 189, 248, 0.18); color: #38bdf8; border: 1px solid rgba(56, 189, 248, 0.4); }"
        "QGroupBox { background-color: #111827; border: 1px solid #1e293b; border-radius: 10px; margin-top: 12px; padding: 14px 12px 12px 12px; font-weight: 600; color: #f1f5f9; }"
        "QGroupBox::title { subcontrol-origin: margin; subcontrol-position: top left; left: 12px; padding: 0 6px; color: #94a3b8; }"
        "QPushButton { background-color: #1e293b; color: #f1f5f9; border: 1px solid #334155; border-radius: 7px; padding: 7px 14px; font-weight: 600; }"
        "QPushButton:hover:enabled { border-color: #38bdf8; background-color: #243247; }"
        "QPushButton:disabled { color: #64748b; background-color: #0f172a; border-color: #1e293b; }"
        "QPushButton#primaryBtn { background-color: #0284c7; border-color: #38bdf8; color: #f8fafc; }"
        "QPushButton#primaryBtn:hover:enabled { background-color: #0ea5e9; }"
        "QLineEdit, QComboBox, QPlainTextEdit, QSpinBox { background-color: #0f172a; color: #f1f5f9; border: 1px solid #334155; border-radius: 6px; padding: 6px 8px; }"
        "QLineEdit:focus, QComboBox:focus, QPlainTextEdit:focus { border-color: #38bdf8; }"
        "QTableWidget { background-color: #0f172a; alternate-background-color: #131c31; gridline-color: #1e293b; border: 1px solid #1e293b; border-radius: 6px; selection-background-color: rgba(56, 189, 248, 0.22); selection-color: #f8fafc; }"
        "QHeaderView::section { background-color: #1e293b; color: #94a3b8; padding: 6px 8px; border: none; border-right: 1px solid #0f172a; font-weight: 600; }"
        "QTabWidget::pane { border: 1px solid #1e293b; border-radius: 8px; background-color: #0b1120; }"
        "QTabBar::tab { background-color: #0f172a; color: #94a3b8; padding: 8px 14px; margin-right: 4px; border-top-left-radius: 6px; border-top-right-radius: 6px; font-weight: 600; }"
        "QTabBar::tab:selected { background-color: #1e293b; color: #38bdf8; }"
        "QStatusBar { background-color: #0f172a; color: #94a3b8; border-top: 1px solid #1e293b; }"
    ));
}

void MainWindow::buildUi()
{
    auto *centralWidget = new QWidget(this);
    auto *rootLayout = new QHBoxLayout(centralWidget);
    rootLayout->setContentsMargins(0, 0, 0, 0);
    rootLayout->setSpacing(0);

    // Left Sidebar
    auto *sidebar = new QFrame(centralWidget);
    sidebar->setObjectName(QStringLiteral("sidebar"));
    sidebar->setFixedWidth(235);
    auto *sideLayout = new QVBoxLayout(sidebar);
    sideLayout->setContentsMargins(12, 16, 12, 12);
    sideLayout->setSpacing(10);

    auto *brandRow = new QHBoxLayout;
    auto *iconLabel = new QLabel(sidebar);
    iconLabel->setPixmap(QIcon(QStringLiteral(":/icons/romy-manager.svg")).pixmap(36, 36));
    auto *brandText = new QVBoxLayout;
    brandText->setSpacing(1);
    auto *brandTitle = new QLabel(tr("Romy Manager"), sidebar);
    brandTitle->setObjectName(QStringLiteral("brandTitle"));
    auto *brandSub = new QLabel(tr("Local AI Ecosystem"), sidebar);
    brandSub->setObjectName(QStringLiteral("brandSub"));
    brandText->addWidget(brandTitle);
    brandText->addWidget(brandSub);
    brandRow->addWidget(iconLabel);
    brandRow->addLayout(brandText, 1);
    sideLayout->addLayout(brandRow);

    navList_ = new QListWidget(sidebar);
    navList_->setObjectName(QStringLiteral("navList"));
    navList_->addItem(tr("Home & Coach"));
    navList_->addItem(tr("What Romy Can Do"));
    navList_->addItem(tr("Models & Tools"));
    navList_->addItem(tr("Memory & Knowledge"));
    navList_->addItem(tr("Imports & Ownership"));
    navList_->addItem(tr("Storage"));
    navList_->addItem(tr("Advanced"));
    sideLayout->addWidget(navList_, 1);

    auto *openFaceBtn = new QPushButton(tr("Open Romy-Face ↗"), sidebar);
    openFaceBtn->setObjectName(QStringLiteral("primaryBtn"));
    connect(openFaceBtn, &QPushButton::clicked, this, &MainWindow::openRomyFace);
    sideLayout->addWidget(openFaceBtn);

    auto *installerBtn = new QPushButton(tr("Setup Wizard…"), sidebar);
    connect(installerBtn, &QPushButton::clicked, this, &MainWindow::openEnvironmentInstaller);
    sideLayout->addWidget(installerBtn);

    expertModeCheck_ = new QCheckBox(tr("Expert Mode"), sidebar);
    expertModeCheck_->setToolTip(tr("Show advanced administration, raw storage diagnostics, imports, and runtime controls."));
    connect(expertModeCheck_, &QCheckBox::toggled, this, &MainWindow::setExpertMode);
    sideLayout->addWidget(expertModeCheck_);

    auto *connCard = new QGroupBox(tr("Romy Core"), sidebar);
    auto *connCardLayout = new QVBoxLayout(connCard);
    connCardLayout->setSpacing(4);
    connectionStateLabel_ = new QLabel(tr("Checking…"), connCard);
    serviceLabel_ = new QLabel(tr("—"), connCard);
    apiVersionLabel_ = new QLabel(tr("—"), connCard);
    checkedAtLabel_ = new QLabel(tr("—"), connCard);
    checkedAtLabel_->setWordWrap(true);
    toggleConnBtn_ = new QPushButton(tr("Connection Settings…"), connCard);
    connCardLayout->addWidget(connectionStateLabel_);
    connCardLayout->addWidget(serviceLabel_);
    connCardLayout->addWidget(apiVersionLabel_);
    connCardLayout->addWidget(checkedAtLabel_);
    connCardLayout->addWidget(toggleConnBtn_);
    sideLayout->addWidget(connCard);

    // Main Content Area
    auto *contentWrap = new QWidget(centralWidget);
    auto *contentLayout = new QVBoxLayout(contentWrap);
    contentLayout->setContentsMargins(16, 14, 16, 12);
    contentLayout->setSpacing(10);

    connectionDrawer_ = new QGroupBox(tr("Romy Core Connection"), contentWrap);
    auto *connectionLayout = new QHBoxLayout(connectionDrawer_);
    apiBaseUrlEdit_ = new QLineEdit(connectionDrawer_);
    apiBaseUrlEdit_->setClearButtonEnabled(true);
    apiBaseUrlEdit_->setPlaceholderText(QStringLiteral("http://127.0.0.1:8092/api/v1"));
    checkConnectionButton_ = new QPushButton(tr("Reconnect"), connectionDrawer_);
    auto *drawerInstallBtn = new QPushButton(tr("Run Setup Wizard…"), connectionDrawer_);
    drawerInstallBtn->setObjectName(QStringLiteral("primaryBtn"));
    connect(drawerInstallBtn, &QPushButton::clicked, this, &MainWindow::openEnvironmentInstaller);
    connectionLayout->addWidget(new QLabel(tr("Core API URL"), connectionDrawer_));
    connectionLayout->addWidget(apiBaseUrlEdit_, 1);
    connectionLayout->addWidget(checkConnectionButton_);
    connectionLayout->addWidget(drawerInstallBtn);
    connectionDrawer_->setVisible(false);
    connect(toggleConnBtn_, &QPushButton::clicked, this, [this]() {
        if (connectionDrawer_) {
            connectionDrawer_->setVisible(!connectionDrawer_->isVisible());
        }
    });
    contentLayout->addWidget(connectionDrawer_);

    mainStack_ = new QStackedWidget(contentWrap);
    homePage_ = new HomePage(&apiClient_, mainStack_);
    pipelinesPage_ = new PipelinesPage(&apiClient_, mainStack_);
    catalogPage_ = new CatalogPage(&apiClient_, mainStack_);
    memoryPage_ = new MemoryPage(&apiClient_, mainStack_);
    importsPage_ = new ImportsPage(&apiClient_, mainStack_);

    mainStack_->addWidget(homePage_);           // 0: Home & Coach
    mainStack_->addWidget(pipelinesPage_);      // 1: Pipelines & Possibilities
    mainStack_->addWidget(catalogPage_);        // 2: Sources & Catalog
    mainStack_->addWidget(memoryPage_);         // 3: Memory & Knowledge
    mainStack_->addWidget(importsPage_);        // 4: Imports & Ownership
    mainStack_->addWidget(buildStoragePage());  // 5: Storage
    mainStack_->addWidget(buildAdvancedPage()); // 6: Advanced (Overview, Backends, Models, Assignments, Runtime)

    contentLayout->addWidget(mainStack_, 1);

    rootLayout->addWidget(sidebar);
    rootLayout->addWidget(contentWrap, 1);

    setCentralWidget(centralWidget);
}

QWidget *MainWindow::buildAdvancedPage()
{
    auto *page = new QWidget(mainStack_);
    auto *layout = new QVBoxLayout(page);
    layout->setContentsMargins(0, 0, 0, 0);

    auto *note = new QLabel(
        tr("Advanced administration: direct backend registration, passive local observation, "
           "raw model inventory/jobs, capability assignments, and runtime process supervision."),
        page);
    note->setWordWrap(true);
    layout->addWidget(note);

    pages_ = new QTabWidget(page);
    pages_->addTab(buildOverviewPage(), tr("System Overview"));
    pages_->addTab(buildBackendsPage(), tr("Backends && Discovery"));
    pages_->addTab(buildModelsPage(), tr("Models && Jobs"));
    assignmentsPage_ = new AssignmentsPage(&apiClient_, pages_);
    pages_->addTab(assignmentsPage_, tr("Assignments"));
    runtimePage_ = new RuntimePage(&apiClient_, pages_);
    pages_->addTab(runtimePage_, tr("Runtimes"));
    layout->addWidget(pages_, 1);
    return page;
}

void MainWindow::openRomyFace()
{
    QUrl url(apiBaseUrlEdit_->text().trimmed());
    if (!url.isValid() || url.host().isEmpty()) {
        url = QUrl(QStringLiteral("http://127.0.0.1:8092/"));
    } else {
        url.setPath(QStringLiteral("/"));
        url.setQuery(QString());
        url.setFragment(QString());
    }
    QDesktopServices::openUrl(url);
}

void MainWindow::openEnvironmentInstaller()
{
    InstallerWizardDialog dlg(&apiClient_, this);
    connect(&dlg, &InstallerWizardDialog::installationCompleted, this, [this]() {
        checkCoreConnection();
        if (homePage_) {
            homePage_->refresh();
        }
    });
    dlg.exec();
}

void MainWindow::setExpertMode(bool enabled)
{
    if (navList_) {
        for (int row = 4; row < navList_->count(); ++row) {
            if (auto *item = navList_->item(row)) {
                item->setHidden(!enabled);
            }
        }
        if (!enabled && navList_->currentRow() >= 4) {
            navList_->setCurrentRow(0);
        }
    }
    if (toggleConnBtn_) {
        toggleConnBtn_->setVisible(enabled);
    }
    if (serviceLabel_) {
        serviceLabel_->setVisible(enabled);
    }
    if (apiVersionLabel_) {
        apiVersionLabel_->setVisible(enabled);
    }
    if (checkedAtLabel_) {
        checkedAtLabel_->setVisible(enabled);
    }
    if (!enabled && connectionDrawer_ && connectionStateLabel_ && connectionStateLabel_->text() == tr("Connected")) {
        connectionDrawer_->setVisible(false);
    }
    if (homePage_) {
        homePage_->setExpertMode(enabled);
    }
    if (catalogPage_) {
        catalogPage_->setExpertMode(enabled);
    }
    if (memoryPage_) {
        memoryPage_->setExpertMode(enabled);
    }

    QSettings settings;
    settings.beginGroup(QStringLiteral("ui"));
    settings.setValue(QStringLiteral("expertMode"), enabled);
    settings.endGroup();
}

void MainWindow::navigateTo(int sectionIndex)
{
    if (!mainStack_ || sectionIndex < 0 || sectionIndex >= mainStack_->count()) {
        return;
    }
    mainStack_->setCurrentIndex(sectionIndex);
    if (modelJobsTimer_) {
        modelJobsTimer_->stop();
    }
    if (!connectionStateLabel_ || connectionStateLabel_->text() != tr("Connected")) {
        return;
    }
    switch (sectionIndex) {
    case 0:
        if (homePage_) homePage_->refresh();
        break;
    case 1:
        if (pipelinesPage_) pipelinesPage_->refresh();
        break;
    case 2:
        if (catalogPage_) catalogPage_->refresh();
        break;
    case 3:
        if (memoryPage_) memoryPage_->refresh();
        break;
    case 4:
        if (importsPage_) importsPage_->refresh();
        break;
    case 5:
        refreshStorage();
        break;
    case 6:
        if (pages_) {
            const int sub = pages_->currentIndex();
            if (sub == 0) refreshOverview();
            else if (sub == 1) {
                apiClient_.getJson(QStringLiteral("providers"));
                apiClient_.getJson(QStringLiteral("connector-types"));
                apiClient_.getJson(QStringLiteral("backends"));
                apiClient_.getJson(QStringLiteral("connectors"));
                apiClient_.getJson(QStringLiteral("runtime"));
            } else if (sub == 2) {
                refreshModels();
                if (modelJobsTimer_) modelJobsTimer_->start();
            } else if (sub == 3 && assignmentsPage_) {
                assignmentsPage_->refresh();
            } else if (sub == 4 && runtimePage_) {
                runtimePage_->refresh();
            }
        }
        break;
    default:
        break;
    }
}

QWidget *MainWindow::buildOverviewPage()
{
    auto *page = new QWidget(pages_);
    auto *overviewLayout = new QGridLayout(page);

    auto createSummaryPanel = [page, overviewLayout](const QString &title,
                                                      QLabel *&summary,
                                                      int row, int column) {
        auto *panel = new QGroupBox(title, page);
        auto *panelLayout = new QVBoxLayout(panel);
        summary = new QLabel(QObject::tr("Waiting for Core connection"), panel);
        summary->setWordWrap(true);
        panelLayout->addWidget(summary);
        overviewLayout->addWidget(panel, row, column);
    };

    createSummaryPanel(tr("Hardware"), hardwareSummaryLabel_, 0, 0);
    createSummaryPanel(tr("Backends"), backendsSummaryLabel_, 0, 1);
    createSummaryPanel(tr("Runtime"), runtimeSummaryLabel_, 1, 0);
    createSummaryPanel(tr("Recent jobs"), jobsSummaryLabel_, 1, 1);
    // Summary panels stay compact; unused page space remains below them rather
    // than stretching four short summaries into oversized empty cards.
    overviewLayout->setColumnStretch(0, 1);
    overviewLayout->setColumnStretch(1, 1);
    overviewLayout->setRowStretch(0, 0);
    overviewLayout->setRowStretch(1, 0);
    overviewLayout->setRowStretch(2, 1);
    return page;
}

QWidget *MainWindow::buildBackendsPage()
{
    auto *page = new QWidget(pages_);
    auto *layout = new QVBoxLayout(page);

    auto *intro = new QLabel(
        tr("Romy manages Romy and operates only resources she owns across their lifecycle. "
           "External entries are passive observation metadata only: Romy does not probe, "
           "query, route or operate non-owned services."),
        page);
    intro->setWordWrap(true);

    backendsTable_ = new QTableWidget(page);
    configureTable(backendsTable_, {
        tr("ID"), tr("Name"), tr("Provider"), tr("Endpoint"), tr("Lifecycle"),
        tr("Status"), tr("Enabled"), tr("Execution target"), tr("Model store path")
    });
    backendsTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    backendsTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    backendsTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    backendsTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::Stretch);
    backendsTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    backendsTable_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::ResizeToContents);
    backendsTable_->horizontalHeader()->setSectionResizeMode(6, QHeaderView::ResizeToContents);
    backendsTable_->horizontalHeader()->setSectionResizeMode(7, QHeaderView::ResizeToContents);
    backendsTable_->horizontalHeader()->setSectionResizeMode(8, QHeaderView::Stretch);

    auto *actions = new QHBoxLayout;
    auto *addButton = new QPushButton(tr("Add backend"), page);
    editBackendButton_ = new QPushButton(tr("Edit"), page);
    checkHealthButton_ = new QPushButton(tr("Check Health"), page);
    probeBackendButton_ = new QPushButton(tr("Probe (Managed)"), page);
    removeBackendButton_ = new QPushButton(tr("Remove"), page);
    auto *refreshButton = new QPushButton(tr("Refresh"), page);

    editBackendButton_->setEnabled(false);
    checkHealthButton_->setEnabled(false);
    probeBackendButton_->setEnabled(false);
    removeBackendButton_->setEnabled(false);

    actions->addWidget(addButton);
    actions->addWidget(editBackendButton_);
    actions->addWidget(checkHealthButton_);
    actions->addWidget(probeBackendButton_);
    actions->addWidget(removeBackendButton_);
    actions->addStretch(1);
    actions->addWidget(refreshButton);

    auto *discoverBox = new QGroupBox(tr("Passive Local Observation (Informational Only — No External Probing)"), page);
    auto *discoverLayout = new QVBoxLayout(discoverBox);
    auto *discoverHint = new QLabel(
        tr("Passively lists well-known local listening ports and installed executables on PATH "
           "without sending HTTP/API requests to non-owned services. Discovery is informational "
           "only and never connects to or modifies external resources."),
        discoverBox);
    discoverHint->setWordWrap(true);

    discoveredTable_ = new QTableWidget(discoverBox);
    configureTable(discoveredTable_, {
        tr("Kind"), tr("Endpoint / Binary"), tr("Ownership"), tr("Registration"), tr("Detail")
    });
    discoveredTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    discoveredTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::Stretch);
    discoveredTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    discoveredTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    discoveredTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::Stretch);

    auto *discoverActions = new QHBoxLayout;
    scanLocalButton_ = new QPushButton(tr("Observe Local Resources"), discoverBox);
    declineDiscoveredButton_ = new QPushButton(tr("Decline Selected"), discoverBox);
    restoreDiscoveredButton_ = new QPushButton(tr("Restore Declined"), discoverBox);
    declineDiscoveredButton_->setEnabled(false);
    restoreDiscoveredButton_->setEnabled(false);
    discoverActions->addWidget(scanLocalButton_);
    discoverActions->addWidget(declineDiscoveredButton_);
    discoverActions->addWidget(restoreDiscoveredButton_);
    discoverActions->addStretch(1);

    discoverLayout->addWidget(discoverHint);
    discoverLayout->addWidget(discoveredTable_, 1);
    discoverLayout->addLayout(discoverActions);

    layout->addWidget(intro);
    layout->addWidget(backendsTable_, 2);
    layout->addLayout(actions);
    layout->addWidget(discoverBox, 1);

    connect(addButton, &QPushButton::clicked, this,
            [this]() { openBackendDialog(false); });
    connect(editBackendButton_, &QPushButton::clicked, this,
            [this]() { openBackendDialog(true); });
    connect(checkHealthButton_, &QPushButton::clicked, this,
            &MainWindow::checkSelectedConnectorHealth);
    connect(probeBackendButton_, &QPushButton::clicked, this,
            &MainWindow::probeSelectedBackend);
    connect(removeBackendButton_, &QPushButton::clicked, this,
            &MainWindow::removeSelectedBackend);
    connect(scanLocalButton_, &QPushButton::clicked, this,
            &MainWindow::scanLocalServices);
    connect(declineDiscoveredButton_, &QPushButton::clicked, this,
            &MainWindow::declineSelectedDiscovered);
    connect(restoreDiscoveredButton_, &QPushButton::clicked, this,
            &MainWindow::restoreSelectedDiscovered);
    connect(discoveredTable_, &QTableWidget::itemSelectionChanged, this, [this]() {
        const int row = discoveredTable_->currentRow();
        if (row < 0 || row >= discoveredServices_.size()) {
            declineDiscoveredButton_->setEnabled(false);
            restoreDiscoveredButton_->setEnabled(false);
            return;
        }
        const QJsonObject item = discoveredServices_.at(row).toObject();
        const bool hasCandidate = !item.value(QStringLiteral("candidate_id")).toString().isEmpty();
        const bool declined = item.value(QStringLiteral("declined")).toBool();
        declineDiscoveredButton_->setEnabled(hasCandidate && !declined);
        restoreDiscoveredButton_->setEnabled(hasCandidate && declined);
    });
    connect(refreshButton, &QPushButton::clicked, this, [this]() {
        apiClient_.getJson(QStringLiteral("providers"));
        apiClient_.getJson(QStringLiteral("connector-types"));
        apiClient_.getJson(QStringLiteral("backends"));
        apiClient_.getJson(QStringLiteral("connectors"));
        apiClient_.getJson(QStringLiteral("runtime"));
    });
    connect(backendsTable_, &QTableWidget::itemSelectionChanged, this, [this]() {
        const QString id = selectedBackendId();
        const bool selectedManaged = isBackendManaged(id);
        editBackendButton_->setEnabled(selectedManaged);
        checkHealthButton_->setEnabled(selectedManaged && isBackendEnabled(id));
        probeBackendButton_->setEnabled(selectedManaged);
        removeBackendButton_->setEnabled(selectedManaged);
    });

    return page;
}

QWidget *MainWindow::buildStoragePage()
{
    auto *page = new QWidget(pages_);
    auto *layout = new QVBoxLayout(page);
    auto *tabs = new QTabWidget(page);
    tabs->addTab(buildStorageLocationsPage(), tr("Locations"));
    tabs->addTab(buildModelStoragePage(), tr("Model storage"));
    tabs->addTab(buildKnowledgeStoragePage(), tr("Knowledge Library"));
    layout->addWidget(tabs);
    return page;
}

QWidget *MainWindow::buildStorageLocationsPage()
{
    auto *page = new QWidget;
    auto *outerLayout = new QVBoxLayout(page);

    auto *locationsGroup = new QGroupBox(tr("Application storage locations"), page);
    auto *form = new QFormLayout(locationsGroup);

    const auto addPathEditor = [this](QFormLayout *target, const QString &label,
                                      QLineEdit *&edit, QWidget *parent) {
        auto *row = new QWidget(parent);
        auto *rowLayout = new QHBoxLayout(row);
        rowLayout->setContentsMargins(0, 0, 0, 0);
        edit = new QLineEdit(row);
        edit->setClearButtonEnabled(true);
        auto *browse = new QPushButton(tr("Browse…"), row);
        rowLayout->addWidget(edit, 1);
        rowLayout->addWidget(browse);
        connect(browse, &QPushButton::clicked, this, [this, edit]() {
            const QString path = QFileDialog::getExistingDirectory(
                this, tr("Select storage directory"), edit->text());
            if (!path.isEmpty()) {
                edit->setText(path);
            }
        });
        target->addRow(label, row);
    };

    addPathEditor(form, tr("Fast workspace"), fastWorkspacePathEdit_, locationsGroup);
    addPathEditor(form, tr("Render staging"), renderStagingPathEdit_, locationsGroup);
    addPathEditor(form, tr("Projects"), projectsPathEdit_, locationsGroup);
    addPathEditor(form, tr("Document intake"), documentIntakePathEdit_, locationsGroup);

    assetArchiveEnabledCheck_ = new QCheckBox(tr("Enable optional long-term asset archive"),
                                               locationsGroup);
    form->addRow(QString(), assetArchiveEnabledCheck_);
    addPathEditor(form, tr("Asset archive"), assetArchivePathEdit_, locationsGroup);
    assetArchivePathEdit_->setEnabled(false);
    connect(assetArchiveEnabledCheck_, &QCheckBox::toggled,
            assetArchivePathEdit_, &QLineEdit::setEnabled);

    stageArchiveOnDemandCheck_ = new QCheckBox(
        tr("Stage archive assets into fast storage on demand"), locationsGroup);
    form->addRow(QString(), stageArchiveOnDemandCheck_);

    stagingCleanupPolicyCombo_ = new QComboBox(locationsGroup);
    stagingCleanupPolicyCombo_->addItem(tr("Manual — never clean automatically"),
                                        QStringLiteral("manual"));
    stagingCleanupPolicyCombo_->addItem(tr("After successful processing"),
                                        QStringLiteral("after_success"));
    stagingCleanupPolicyCombo_->addItem(tr("After delivery"),
                                        QStringLiteral("after_delivery"));
    form->addRow(tr("Staging cleanup policy"), stagingCleanupPolicyCombo_);

    auto *locationNote = new QLabel(
        tr("Saving paths changes configuration only. It does not create directories, "
           "move existing data or alter files. Enter a path manually when the target "
           "directory does not exist yet; Browse selects an existing directory."),
        locationsGroup);
    locationNote->setWordWrap(true);

    auto *legacyNote = new QLabel(locationsGroup);
    legacyNote->setWordWrap(true);
    legacyNote->setText(
        tr("Knowledge Library storage is separate and is configured by the Library "
           "service. Romy Core's legacy knowledge_base setting is retained for "
           "migration compatibility only."));
    knowledgeLegacyPathLabel_ = legacyNote;

    auto *locationActions = new QHBoxLayout;
    auto *saveLocationsButton = new QPushButton(tr("Save locations"), locationsGroup);
    auto *refreshDiagnosticsButton = new QPushButton(tr("Refresh diagnostics"), locationsGroup);
    locationActions->addWidget(saveLocationsButton);
    locationActions->addStretch(1);
    locationActions->addWidget(refreshDiagnosticsButton);

    form->addRow(locationNote);
    form->addRow(legacyNote);
    form->addRow(locationActions);

    auto *diagnosticsGroup = new QGroupBox(tr("Storage diagnostics — checked by Core"), page);
    auto *diagnosticsLayout = new QVBoxLayout(diagnosticsGroup);
    storageDiagnosticsTable_ = new QTableWidget(diagnosticsGroup);
    configureTable(storageDiagnosticsTable_, {
        tr("Location"), tr("Path"), tr("Enabled"), tr("Exists"),
        tr("Writable"), tr("Mount"), tr("Filesystem"), tr("Capacity"),
        tr("Available"), tr("Warning")
    });
    storageDiagnosticsTable_->horizontalHeader()->setSectionResizeMode(QHeaderView::ResizeToContents);
    storageDiagnosticsTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::Stretch);
    storageDiagnosticsTable_->horizontalHeader()->setSectionResizeMode(9, QHeaderView::Stretch);
    storageDiagnosticsTable_->setMinimumHeight(170);
    storageDiagnosticsTable_->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Expanding);
    diagnosticsLayout->addWidget(storageDiagnosticsTable_);

    // The settings form has a predictable natural height. Keep it visible and
    // give the diagnostics table the remaining page height.
    locationsGroup->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Maximum);
    diagnosticsGroup->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Expanding);
    outerLayout->addWidget(locationsGroup);
    outerLayout->addWidget(diagnosticsGroup, 1);

    connect(saveLocationsButton, &QPushButton::clicked,
            this, &MainWindow::saveStorageSettings);
    connect(refreshDiagnosticsButton, &QPushButton::clicked,
            this, &MainWindow::refreshStorageDiagnostics);
    return page;
}

QWidget *MainWindow::buildModelStoragePage()
{
    auto *page = new QWidget;
    auto *layout = new QVBoxLayout(page);

    auto *rootGroup = new QGroupBox(tr("Shared model-storage root"), page);
    auto *rootLayout = new QFormLayout(rootGroup);
    auto *rootRow = new QWidget(rootGroup);
    auto *rootRowLayout = new QHBoxLayout(rootRow);
    rootRowLayout->setContentsMargins(0, 0, 0, 0);
    modelStorageRootEdit_ = new QLineEdit(rootRow);
    modelStorageRootEdit_->setClearButtonEnabled(true);
    auto *browseRootButton = new QPushButton(tr("Browse…"), rootRow);
    rootRowLayout->addWidget(modelStorageRootEdit_, 1);
    rootRowLayout->addWidget(browseRootButton);
    rootLayout->addRow(tr("Model root"), rootRow);

    modelStoragePolicyLabel_ = new QLabel(
        tr("Provider-specific model directories are maintained beneath this root. "
           "The selected provider adapter retains ownership of its native file layout."),
        rootGroup);
    modelStoragePolicyLabel_->setWordWrap(true);
    rootLayout->addRow(modelStoragePolicyLabel_);

    auto *storeGroup = new QGroupBox(tr("Provider model stores"), page);
    auto *storeLayout = new QVBoxLayout(storeGroup);
    modelStoresTable_ = new QTableWidget(storeGroup);
    configureTable(modelStoresTable_, {
        tr("Provider"), tr("Store"), tr("Path"), tr("Ownership"),
        tr("Enabled"), tr("Read-only")
    });
    modelStoresTable_->horizontalHeader()->setSectionResizeMode(QHeaderView::ResizeToContents);
    modelStoresTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::Stretch);
    modelStoresTable_->setMinimumHeight(120);
    storeLayout->addWidget(modelStoresTable_);

    auto *actions = new QHBoxLayout;
    auto *saveRootButton = new QPushButton(tr("Save model root"), page);
    auto *prepareButton = new QPushButton(tr("Prepare model directories…"), page);
    auto *refreshModelDiagnosticsButton = new QPushButton(tr("Refresh diagnostics"), page);
    actions->addWidget(saveRootButton);
    actions->addWidget(prepareButton);
    actions->addStretch(1);
    actions->addWidget(refreshModelDiagnosticsButton);

    auto *diagnosticTabs = new QTabWidget(page);
    modelStorageDiagnosticsView_ = new QPlainTextEdit(diagnosticTabs);
    modelStorageDiagnosticsView_->setReadOnly(true);
    modelStorageDiagnosticsView_->setLineWrapMode(QPlainTextEdit::WidgetWidth);
    modelStorageDiagnosticsView_->setMinimumHeight(220);
    modelStorageDiagnosticsView_->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Expanding);
    modelStoreDiscoveryView_ = new QPlainTextEdit(diagnosticTabs);
    modelStoreDiscoveryView_->setReadOnly(true);
    modelStoreDiscoveryView_->setLineWrapMode(QPlainTextEdit::WidgetWidth);
    modelStoreDiscoveryView_->setMinimumHeight(220);
    modelStoreDiscoveryView_->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Expanding);
    diagnosticTabs->setMinimumHeight(260);
    diagnosticTabs->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Expanding);
    diagnosticTabs->addTab(modelStorageDiagnosticsView_, tr("Path diagnostics"));
    diagnosticTabs->addTab(modelStoreDiscoveryView_, tr("Provider discovery"));

    auto *warning = new QLabel(
        tr("Changing this root updates Romy's configured path references; it does not "
           "move existing model files. Review diagnostics and provider discovery before "
           "preparing directories or migrating any existing store."),
        page);
    warning->setWordWrap(true);

    layout->addWidget(rootGroup);
    layout->addWidget(storeGroup, 1);
    layout->addLayout(actions);
    layout->addWidget(diagnosticTabs, 1);
    layout->addWidget(warning);

    connect(browseRootButton, &QPushButton::clicked, this, [this]() {
        const QString path = QFileDialog::getExistingDirectory(
            this, tr("Select model-storage root"), modelStorageRootEdit_->text());
        if (!path.isEmpty()) {
            modelStorageRootEdit_->setText(path);
        }
    });
    connect(saveRootButton, &QPushButton::clicked,
            this, &MainWindow::saveModelStorageSettings);
    connect(prepareButton, &QPushButton::clicked,
            this, &MainWindow::prepareModelStorage);
    connect(refreshModelDiagnosticsButton, &QPushButton::clicked,
            this, &MainWindow::refreshModelStorageDiagnostics);
    return page;
}

QWidget *MainWindow::buildKnowledgeStoragePage()
{
    auto *page = new QWidget;
    auto *layout = new QVBoxLayout(page);
    auto *group = new QGroupBox(tr("Independent Knowledge Library"), page);
    auto *groupLayout = new QVBoxLayout(group);
    auto *description = new QLabel(
        tr("The Knowledge Library owns its collections, source files, context data, "
           "indexes and ingestion workspace. Its primary data root must be configurable "
           "independently of Romy's model-storage root and fast workspace."),
        group);
    description->setWordWrap(true);
    auto *status = new QLabel(
        tr("The independent Library service and its storage-settings API are not yet "
           "connected to this Manager build. This page intentionally does not write the "
           "deprecated Romy Core knowledge_base migration field."),
        group);
    status->setWordWrap(true);
    groupLayout->addWidget(description);
    groupLayout->addWidget(status);
    layout->addWidget(group);
    layout->addStretch(1);
    return page;
}


QWidget *MainWindow::buildModelsPage()
{
    auto *page = new QWidget(pages_);
    auto *layout = new QVBoxLayout(page);
    auto *tabs = new QTabWidget(page);

    auto *installedPage = new QWidget(tabs);
    auto *installedLayout = new QVBoxLayout(installedPage);
    auto *installedIntro = new QLabel(
        tr("Inventories are reported by each configured backend. A connector-only backend "
           "may report the model it serves; that read-only inventory does not imply "
           "model installation or deletion support. Endpoints that share a physical "
           "provider store may show the same model; Core coordinates provider changes "
           "across those consumers."),
        installedPage);
    installedIntro->setWordWrap(true);
    installedModelsTable_ = new QTableWidget(installedPage);
    configureTable(installedModelsTable_, {
        tr("Backend"), tr("Model ID"), tr("Display name"), tr("Size"),
        tr("Format"), tr("Family"), tr("Quantization")
    });
    installedModelsTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    installedModelsTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::Stretch);
    installedModelsTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::Stretch);
    installedModelsTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    auto *installedActions = new QHBoxLayout;
    auto *refreshInstalledButton = new QPushButton(tr("Refresh inventory"), installedPage);
    deleteSelectedModelButton_ = new QPushButton(tr("Remove selected model…"), installedPage);
    deleteSelectedModelButton_->setEnabled(false);
    installedActions->addWidget(refreshInstalledButton);
    installedActions->addStretch(1);
    installedActions->addWidget(deleteSelectedModelButton_);
    installedLayout->addWidget(installedIntro);
    installedLayout->addWidget(installedModelsTable_, 1);
    installedLayout->addLayout(installedActions);
    tabs->addTab(installedPage, tr("Installed models"));

    auto *cataloguePage = new QWidget(tabs);
    auto *catalogueLayout = new QVBoxLayout(cataloguePage);
    auto *catalogueIntro = new QLabel(
        tr("Unified catalogue of models visible through configured provider and connector "
           "backends. Romy only merges artifacts when an inventory exposes an exact "
           "matching digest and format."),
        cataloguePage);
    catalogueIntro->setWordWrap(true);
    unifiedCatalogueTable_ = new QTableWidget(cataloguePage);
    configureTable(unifiedCatalogueTable_, {
        tr("Model"), tr("Providers"), tr("Family"), tr("Parameters"),
        tr("Quantization"), tr("Installed through")
    });
    unifiedCatalogueTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::Stretch);
    unifiedCatalogueTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    unifiedCatalogueTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    unifiedCatalogueTable_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::Stretch);
    auto *refreshCatalogueButton = new QPushButton(tr("Refresh unified catalogue"), cataloguePage);
    catalogueLayout->addWidget(catalogueIntro);
    catalogueLayout->addWidget(unifiedCatalogueTable_, 1);
    catalogueLayout->addWidget(refreshCatalogueButton);
    tabs->addTab(cataloguePage, tr("Unified catalogue"));

    auto *libraryPage = new QWidget(tabs);
    auto *libraryLayout = new QVBoxLayout(libraryPage);
    auto *libraryIntro = new QLabel(
        tr("Search the Ollama Library catalogue. Search results are references only; "
           "nothing is downloaded until you choose a target backend and approve the install."),
        libraryPage);
    libraryIntro->setWordWrap(true);
    auto *searchRow = new QHBoxLayout;
    librarySearchEdit_ = new QLineEdit(libraryPage);
    librarySearchEdit_->setPlaceholderText(tr("Search model names or topics…"));
    auto *searchButton = new QPushButton(tr("Search Library"), libraryPage);
    searchRow->addWidget(librarySearchEdit_, 1);
    searchRow->addWidget(searchButton);
    libraryResultsTable_ = new QTableWidget(libraryPage);
    configureTable(libraryResultsTable_, {
        tr("Model"), tr("Summary"), tr("Source")
    });
    libraryResultsTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    libraryResultsTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::Stretch);
    libraryResultsTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);

    auto *installGroup = new QGroupBox(tr("Install a model"), libraryPage);
    auto *installForm = new QFormLayout(installGroup);
    modelNameEdit_ = new QLineEdit(installGroup);
    modelNameEdit_->setPlaceholderText(tr("e.g. qwen2.5-coder:7b"));
    modelTargetBackendCombo_ = new QComboBox(installGroup);
    installForm->addRow(tr("Model identifier"), modelNameEdit_);
    installForm->addRow(tr("Install through backend"), modelTargetBackendCombo_);
    auto *installActions = new QHBoxLayout;
    installModelButton_ = new QPushButton(tr("Review and install…"), installGroup);
    installActions->addStretch(1);
    installActions->addWidget(installModelButton_);
    installForm->addRow(installActions);

    auto *installNote = new QLabel(
        tr("The provider adapter writes to its native model store under the configured "
           "Romy model-storage root. Core coordinates access to shared stores and verifies "
           "the installed model through configured consumers."),
        libraryPage);
    installNote->setWordWrap(true);

    libraryLayout->addWidget(libraryIntro);
    libraryLayout->addLayout(searchRow);
    libraryLayout->addWidget(libraryResultsTable_, 1);
    libraryLayout->addWidget(installGroup);
    libraryLayout->addWidget(installNote);
    tabs->addTab(libraryPage, tr("Find models"));

    auto *jobsPage = new QWidget(tabs);
    auto *jobsLayout = new QVBoxLayout(jobsPage);
    auto *jobsIntro = new QLabel(
        tr("Model installation jobs are persisted by Core. Progress is refreshed while "
           "this Models page is open; active downloads can be cancelled here."),
        jobsPage);
    jobsIntro->setWordWrap(true);
    modelJobsTable_ = new QTableWidget(jobsPage);
    configureTable(modelJobsTable_, {
        tr("Model"), tr("Backend"), tr("Status"), tr("Progress"),
        tr("Transferred"), tr("Message")
    });
    modelJobsTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    modelJobsTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    modelJobsTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    modelJobsTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    modelJobsTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    modelJobsTable_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::Stretch);
    auto *jobsActions = new QHBoxLayout;
    auto *refreshJobsButton = new QPushButton(tr("Refresh jobs"), jobsPage);
    cancelModelJobButton_ = new QPushButton(tr("Cancel selected download…"), jobsPage);
    cancelModelJobButton_->setEnabled(false);
    jobsActions->addWidget(refreshJobsButton);
    jobsActions->addStretch(1);
    jobsActions->addWidget(cancelModelJobButton_);
    jobsLayout->addWidget(jobsIntro);
    jobsLayout->addWidget(modelJobsTable_, 1);
    jobsLayout->addLayout(jobsActions);
    tabs->addTab(jobsPage, tr("Jobs"));

    layout->addWidget(tabs);

    connect(refreshInstalledButton, &QPushButton::clicked,
            this, &MainWindow::refreshInstalledModels);
    connect(refreshCatalogueButton, &QPushButton::clicked,
            this, &MainWindow::refreshUnifiedModelCatalogue);
    connect(searchButton, &QPushButton::clicked,
            this, &MainWindow::searchLibraryModels);
    connect(librarySearchEdit_, &QLineEdit::returnPressed,
            this, &MainWindow::searchLibraryModels);
    connect(installModelButton_, &QPushButton::clicked,
            this, &MainWindow::installSelectedModel);
    connect(deleteSelectedModelButton_, &QPushButton::clicked,
            this, &MainWindow::deleteSelectedModel);
    connect(cancelModelJobButton_, &QPushButton::clicked,
            this, &MainWindow::cancelSelectedModelJob);
    connect(installedModelsTable_, &QTableWidget::itemSelectionChanged, this, [this]() {
        const int row = installedModelsTable_->currentRow();
        QString providerId;
        if (row >= 0 && installedModelsTable_->item(row, 0)) {
            const QString backendId = installedModelsTable_->item(row, 0)
                                          ->data(Qt::UserRole).toString();
            for (const QJsonValue &backendValue : backends_) {
                const QJsonObject backend = backendValue.toObject();
                if (backend.value(QStringLiteral("id")).toString() == backendId) {
                    providerId = backend.value(QStringLiteral("provider")).toString();
                    break;
                }
            }
        }
        bool lifecycleAvailable = false;
        for (const QJsonValue &providerValue : providers_) {
            const QJsonObject provider = providerValue.toObject();
            if (provider.value(QStringLiteral("id")).toString() == providerId
                && provider.value(QStringLiteral("status")).toString()
                    == QStringLiteral("available")) {
                lifecycleAvailable = true;
                break;
            }
        }
        deleteSelectedModelButton_->setEnabled(row >= 0 && lifecycleAvailable);
        deleteSelectedModelButton_->setToolTip(
            row >= 0 && !lifecycleAvailable
                ? tr("This connector reports a read-only served-model inventory; model deletion is not supported.")
                : QString());
    });
    connect(libraryResultsTable_, &QTableWidget::itemSelectionChanged, this, [this]() {
        const int row = libraryResultsTable_->currentRow();
        if (row >= 0 && libraryResultsTable_->item(row, 0)) {
            modelNameEdit_->setText(libraryResultsTable_->item(row, 0)->text());
        }
    });
    connect(libraryResultsTable_, &QTableWidget::itemDoubleClicked, this, [this]() {
        modelNameEdit_->setFocus();
    });
    connect(refreshJobsButton, &QPushButton::clicked,
            this, &MainWindow::refreshModelJobs);
    connect(modelJobsTable_, &QTableWidget::itemSelectionChanged, this, [this]() {
        const int row = modelJobsTable_->currentRow();
        bool active = false;
        if (row >= 0 && modelJobsTable_->item(row, 2)) {
            const QString status = modelJobsTable_->item(row, 2)->text();
            active = status == QStringLiteral("queued")
                || status == QStringLiteral("running")
                || status == QStringLiteral("cancelling");
        }
        cancelModelJobButton_->setEnabled(active);
    });

    return page;
}

void MainWindow::refreshModels()
{
    refreshInstalledModels();
    refreshUnifiedModelCatalogue();
    refreshModelJobs();
    apiClient_.getJson(QStringLiteral("providers"));
    apiClient_.getJson(QStringLiteral("backends"));
}

void MainWindow::refreshInstalledModels()
{
    if (installedModelsTable_) {
        installedModelsTable_->setRowCount(0);
    }
    apiClient_.getJson(QStringLiteral("models"));
}

void MainWindow::refreshUnifiedModelCatalogue()
{
    if (unifiedCatalogueTable_) {
        unifiedCatalogueTable_->setRowCount(0);
    }
    apiClient_.getJson(QStringLiteral("models/catalog"));
}

void MainWindow::refreshModelJobs()
{
    if (modelJobsTable_) {
        apiClient_.getJson(QStringLiteral("jobs"));
    }
}

void MainWindow::searchLibraryModels()
{
    const QString query = librarySearchEdit_->text().trimmed();
    if (query.isEmpty()) {
        QMessageBox::information(this, tr("Search Ollama Library"),
                                 tr("Enter a search term first."));
        return;
    }
    libraryResultsTable_->setRowCount(0);
    QUrlQuery parameters;
    parameters.addQueryItem(QStringLiteral("q"), query);
    apiClient_.getJson(QStringLiteral("catalog/ollama/search"), parameters);
}

void MainWindow::populateModelTargetBackends()
{
    if (!modelTargetBackendCombo_) {
        return;
    }
    const QString previous = modelTargetBackendCombo_->currentData().toString();
    modelTargetBackendCombo_->clear();
    for (const QJsonValue &value : backends_) {
        const QJsonObject backend = value.toObject();
        if (!backend.value(QStringLiteral("enabled")).toBool()) {
            continue;
        }
        const QString id = backend.value(QStringLiteral("id")).toString();
        if (!isBackendManaged(id)) {
            continue;
        }
        const QString provider = backend.value(QStringLiteral("provider")).toString();
        bool lifecycleAvailable = false;
        for (const QJsonValue &providerValue : providers_) {
            const QJsonObject providerInfo = providerValue.toObject();
            if (providerInfo.value(QStringLiteral("id")).toString() == provider
                && providerInfo.value(QStringLiteral("status")).toString()
                    == QStringLiteral("available")) {
                lifecycleAvailable = true;
                break;
            }
        }
        if (!lifecycleAvailable) {
            continue;
        }
        const QString name = backend.value(QStringLiteral("display_label")).toString(
            backend.value(QStringLiteral("name")).toString(id));
        modelTargetBackendCombo_->addItem(
            tr("%1 — %2 (%3)").arg(name, provider, id), id);
    }
    const int previousIndex = modelTargetBackendCombo_->findData(previous);
    if (previousIndex >= 0) {
        modelTargetBackendCombo_->setCurrentIndex(previousIndex);
    }
}

void MainWindow::populateInstalledModels()
{
    installedModelsTable_->setRowCount(0);
    for (const QJsonValue &backendValue : installedModelBackends_) {
        const QJsonObject result = backendValue.toObject();
        const QJsonObject backend = result.value(QStringLiteral("backend")).toObject();
        const QString backendId = backend.value(QStringLiteral("id")).toString();
        const QString backendName = backend.value(QStringLiteral("name")).toString(backendId);
        const QString provider = backend.value(QStringLiteral("provider")).toString();
        const QString error = result.value(QStringLiteral("error")).toString();
        const QJsonArray models = result.value(QStringLiteral("models")).toArray();
        if (!error.isEmpty()) {
            const int row = installedModelsTable_->rowCount();
            installedModelsTable_->insertRow(row);
            installedModelsTable_->setItem(row, 0, cell(backendName + QStringLiteral(" (") + backendId + QLatin1Char(')')));
            installedModelsTable_->setItem(row, 1, cell(tr("Inventory unavailable")));
            installedModelsTable_->setItem(row, 2, cell(error));
            continue;
        }
        for (const QJsonValue &modelValue : models) {
            const QJsonObject model = modelValue.toObject();
            const int row = installedModelsTable_->rowCount();
            installedModelsTable_->insertRow(row);
            auto *backendCell = cell(backendName + QStringLiteral(" (") + backendId + QLatin1Char(')'));
            backendCell->setData(Qt::UserRole, backendId);
            installedModelsTable_->setItem(row, 0, backendCell);
            const QString modelId = model.value(QStringLiteral("model")).toString(
                model.value(QStringLiteral("name")).toString());
            auto *modelCell = cell(modelId);
            modelCell->setData(Qt::UserRole, modelId);
            installedModelsTable_->setItem(row, 1, modelCell);
            installedModelsTable_->setItem(row, 2, cell(model.value(QStringLiteral("name")).toString()));
            installedModelsTable_->setItem(row, 3, cell(formatBytes(model.value(QStringLiteral("size")).toDouble())));
            const QJsonObject details = model.value(QStringLiteral("details")).toObject();
            installedModelsTable_->setItem(row, 4, cell(details.value(QStringLiteral("format")).toString()));
            installedModelsTable_->setItem(row, 5, cell(details.value(QStringLiteral("family")).toString()));
            installedModelsTable_->setItem(row, 6, cell(
                details.value(QStringLiteral("quantization_level")).toString()));
            if (!provider.isEmpty()) {
                installedModelsTable_->item(row, 0)->setToolTip(provider);
            }
        }
    }
}

void MainWindow::populateUnifiedModelCatalogue()
{
    unifiedCatalogueTable_->setRowCount(0);
    const QJsonArray entries = unifiedModelCatalogue_.value(QStringLiteral("entries")).toArray();
    for (const QJsonValue &entryValue : entries) {
        const QJsonObject entry = entryValue.toObject();
        const QJsonArray artifacts = entry.value(QStringLiteral("artifacts")).toArray();
        for (const QJsonValue &artifactValue : artifacts) {
            const QJsonObject artifact = artifactValue.toObject();
            const int row = unifiedCatalogueTable_->rowCount();
            unifiedCatalogueTable_->insertRow(row);
            unifiedCatalogueTable_->setItem(row, 0, cell(entry.value(QStringLiteral("name")).toString()));
            QStringList providers;
            for (const QJsonValue &providerValue : artifact.value(QStringLiteral("providers")).toArray()) {
                providers.append(providerValue.toString());
            }
            unifiedCatalogueTable_->setItem(row, 1, cell(providers.join(QStringLiteral(", "))));
            unifiedCatalogueTable_->setItem(row, 2, cell(entry.value(QStringLiteral("family")).toString()));
            unifiedCatalogueTable_->setItem(row, 3, cell(artifact.value(QStringLiteral("parameter_size")).toString()));
            unifiedCatalogueTable_->setItem(row, 4, cell(artifact.value(QStringLiteral("quantization")).toString()));
            QStringList installations;
            for (const QJsonValue &installationValue : artifact.value(QStringLiteral("installations")).toArray()) {
                const QJsonObject installation = installationValue.toObject();
                installations.append(
                    installation.value(QStringLiteral("backend_id")).toString()
                    + QStringLiteral(" / ")
                    + installation.value(QStringLiteral("model_id")).toString());
            }
            unifiedCatalogueTable_->setItem(row, 5, cell(installations.join(QStringLiteral("; "))));
        }
    }

    const QJsonArray errors = unifiedModelCatalogue_.value(QStringLiteral("errors")).toArray();
    for (const QJsonValue &errorValue : errors) {
        const QJsonObject error = errorValue.toObject();
        const int row = unifiedCatalogueTable_->rowCount();
        unifiedCatalogueTable_->insertRow(row);
        unifiedCatalogueTable_->setItem(row, 0, cell(tr("Inventory error: %1").arg(
            error.value(QStringLiteral("backend_id")).toString())));
        unifiedCatalogueTable_->setItem(row, 5, cell(error.value(QStringLiteral("error")).toString()));
    }
}

void MainWindow::populateLibraryResults()
{
    libraryResultsTable_->setRowCount(0);
    for (const QJsonValue &value : libraryResults_) {
        const QJsonObject result = value.toObject();
        const int row = libraryResultsTable_->rowCount();
        libraryResultsTable_->insertRow(row);
        auto *name = cell(result.value(QStringLiteral("name")).toString());
        name->setData(Qt::UserRole, result.value(QStringLiteral("name")).toString());
        libraryResultsTable_->setItem(row, 0, name);
        libraryResultsTable_->setItem(row, 1, cell(result.value(QStringLiteral("summary")).toString()));
        libraryResultsTable_->setItem(row, 2, cell(result.value(QStringLiteral("source")).toString()));
        const QString url = result.value(QStringLiteral("url")).toString();
        if (!url.isEmpty()) {
            name->setToolTip(url);
        }
    }
}

void MainWindow::populateModelJobs()
{
    modelJobsTable_->setRowCount(0);
    for (const QJsonValue &jobValue : modelJobs_) {
        const QJsonObject job = jobValue.toObject();
        if (job.value(QStringLiteral("type")).toString() != QStringLiteral("model.install")) {
            continue;
        }
        const int row = modelJobsTable_->rowCount();
        modelJobsTable_->insertRow(row);
        auto *model = cell(job.value(QStringLiteral("model")).toString());
        model->setData(Qt::UserRole, job.value(QStringLiteral("id")).toString());
        modelJobsTable_->setItem(row, 0, model);
        modelJobsTable_->setItem(row, 1, cell(job.value(QStringLiteral("backend_id")).toString()));
        modelJobsTable_->setItem(row, 2, cell(job.value(QStringLiteral("status")).toString()));
        modelJobsTable_->setItem(row, 3, cell(
            QStringLiteral("%1%").arg(job.value(QStringLiteral("progress")).toDouble(), 0, 'f', 1)));
        const qint64 completed = qint64(job.value(QStringLiteral("bytes_completed")).toDouble());
        const qint64 total = qint64(job.value(QStringLiteral("bytes_total")).toDouble());
        modelJobsTable_->setItem(row, 4, cell(
            total > 0 ? formatBytes(double(completed)) + QStringLiteral(" / ") + formatBytes(double(total))
                      : tr("Not reported")));
        QString message = job.value(QStringLiteral("message")).toString();
        const QString error = job.value(QStringLiteral("error")).toString();
        if (!error.isEmpty()) {
            message += QStringLiteral(" — ") + error;
        }
        modelJobsTable_->setItem(row, 5, cell(message));
    }
    if (modelJobsTable_->currentRow() < 0) {
        cancelModelJobButton_->setEnabled(false);
    }
}

void MainWindow::installSelectedModel()
{
    const QString backendId = modelTargetBackendCombo_->currentData().toString();
    const QString model = modelNameEdit_->text().trimmed();
    if (backendId.isEmpty()) {
        QMessageBox::warning(this, tr("No enabled backend"),
                             tr("Add or enable a provider backend before installing a model."));
        return;
    }
    if (model.isEmpty()) {
        QMessageBox::warning(this, tr("Model identifier required"),
                             tr("Enter a model identifier or select a Library search result."));
        return;
    }
    QString backendName = backendId;
    for (const QJsonValue &value : backends_) {
        const QJsonObject backend = value.toObject();
        if (backend.value(QStringLiteral("id")).toString() == backendId) {
            backendName = backend.value(QStringLiteral("name")).toString(backendId);
            break;
        }
    }
    const QString root = modelStorageSettings_.value(QStringLiteral("root"))
                             .toObject().value(QStringLiteral("path")).toString();
    const auto answer = QMessageBox::warning(
        this, tr("Approve model download"),
        tr("Download model '%1' through %2 (%3)?\n\n"
           "Configured model-storage root:\n%4\n\n"
           "The provider will write its native model data. Romy Core will coordinate "
           "shared-store access and record download progress.")
            .arg(model, backendName, backendId, root.isEmpty() ? tr("Not reported") : root),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) {
        return;
    }
    apiClient_.postJson(QStringLiteral("backends/") + backendId
                            + QStringLiteral("/models/install"),
                        QJsonObject{
                            {QStringLiteral("model"), model},
                            {QStringLiteral("approved"), true}
                        });
}

void MainWindow::deleteSelectedModel()
{
    const int row = installedModelsTable_->currentRow();
    if (row < 0) {
        return;
    }
    const QString backendId = installedModelsTable_->item(row, 0)
                                  ? installedModelsTable_->item(row, 0)->data(Qt::UserRole).toString()
                                  : QString();
    const QString modelId = installedModelsTable_->item(row, 1)
                                ? installedModelsTable_->item(row, 1)->data(Qt::UserRole).toString()
                                : QString();
    if (backendId.isEmpty() || modelId.isEmpty()) {
        return;
    }
    const auto answer = QMessageBox::warning(
        this, tr("Approve model removal"),
        tr("Ask Romy Core to remove '%1' through backend '%2'?\n\n"
           "Core will refuse removal when the model is assigned to a capability, "
           "has an active download, or cannot be safely identified in its shared store. "
           "The provider adapter performs the deletion.")
            .arg(modelId, backendId),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) {
        return;
    }
    apiClient_.postJson(QStringLiteral("backends/") + backendId
                            + QStringLiteral("/models/delete"),
                        QJsonObject{
                            {QStringLiteral("model"), modelId},
                            {QStringLiteral("approved"), true}
                        });
}

QString MainWindow::selectedModelJobId() const
{
    const int row = modelJobsTable_ ? modelJobsTable_->currentRow() : -1;
    if (row < 0 || !modelJobsTable_->item(row, 0)) {
        return {};
    }
    return modelJobsTable_->item(row, 0)->data(Qt::UserRole).toString();
}

void MainWindow::cancelSelectedModelJob()
{
    const QString id = selectedModelJobId();
    if (id.isEmpty()) {
        return;
    }
    const auto answer = QMessageBox::question(
        this, tr("Cancel model download"),
        tr("Cancel the selected active model download? The provider may already have "
           "received part of the transfer."),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer == QMessageBox::Yes) {
        apiClient_.postJson(QStringLiteral("jobs/") + id + QStringLiteral("/cancel"), {});
    }
}

void MainWindow::loadSettings()
{
    QSettings settings;
    settings.beginGroup(QStringLiteral("core"));
    const QString apiBaseUrl = settings.value(
        QStringLiteral("apiBaseUrl"),
        QStringLiteral("http://127.0.0.1:8092/api/v1")).toString();
    settings.endGroup();

    apiBaseUrlEdit_->setText(apiBaseUrl);

    settings.beginGroup(QStringLiteral("ui"));
    const bool expert = settings.value(QStringLiteral("expertMode"), false).toBool();
    settings.endGroup();
    if (expertModeCheck_) {
        expertModeCheck_->setChecked(expert);
    }
    setExpertMode(expert);
}

void MainWindow::saveSettings()
{
    QSettings settings;
    settings.beginGroup(QStringLiteral("core"));
    settings.setValue(QStringLiteral("apiBaseUrl"),
                      apiBaseUrlEdit_->text().trimmed());
    settings.endGroup();
}

void MainWindow::checkCoreConnection()
{
    const QUrl baseUrl(apiBaseUrlEdit_->text().trimmed());
    const QString scheme = baseUrl.scheme().toLower();

    if (!baseUrl.isValid()
        || baseUrl.host().isEmpty()
        || (scheme != QStringLiteral("http") && scheme != QStringLiteral("https"))) {
        showConnectionFailure(
            tr("Enter a valid HTTP or HTTPS Core API base URL."));
        return;
    }

    saveSettings();
    apiClient_.setBaseUrl(baseUrl);

    checkConnectionButton_->setEnabled(false);
    connectionStateLabel_->setText(tr("Checking…"));
    serviceLabel_->setText(tr("—"));
    apiVersionLabel_->setText(tr("—"));
    checkedAtLabel_->setText(tr("—"));
    statusBar()->showMessage(tr("Checking Romy Core…"));

    hardwareSummaryLabel_->setText(tr("Loading…"));
    backendsSummaryLabel_->setText(tr("Loading…"));
    runtimeSummaryLabel_->setText(tr("Loading…"));
    jobsSummaryLabel_->setText(tr("Loading…"));

    apiClient_.getJson(QStringLiteral("health"));
}

void MainWindow::refreshOverview()
{
    hardwareSummaryLabel_->setText(tr("Loading…"));
    backendsSummaryLabel_->setText(tr("Loading…"));
    runtimeSummaryLabel_->setText(tr("Loading…"));
    jobsSummaryLabel_->setText(tr("Loading…"));

    apiClient_.getJson(QStringLiteral("system/hardware"));
    apiClient_.getJson(QStringLiteral("backends"));
    apiClient_.getJson(QStringLiteral("providers"));
    apiClient_.getJson(QStringLiteral("runtime"));
    apiClient_.getJson(QStringLiteral("jobs"));
}

void MainWindow::refreshStorage()
{
    apiClient_.getJson(QStringLiteral("settings/storage"));
    refreshStorageDiagnostics();
    apiClient_.getJson(QStringLiteral("settings/model-storage"));
    refreshModelStorageDiagnostics();
}

void MainWindow::refreshBackendTable()
{
    backendsTable_->setRowCount(backends_.size());
    for (int row = 0; row < backends_.size(); ++row) {
        const QJsonObject backend = backends_.at(row).toObject();
        const QString id = backend.value(QStringLiteral("id")).toString();
        auto *idItem = cell(id);
        idItem->setData(Qt::UserRole, id);
        backendsTable_->setItem(row, 0, idItem);
        backendsTable_->setItem(row, 1, cell(
            backend.value(QStringLiteral("display_label")).toString(
                backend.value(QStringLiteral("name")).toString())));
        backendsTable_->setItem(row, 2, cell(backend.value(QStringLiteral("provider")).toString()));
        backendsTable_->setItem(row, 3, cell(backend.value(QStringLiteral("base_url")).toString()));
        const bool managed = isBackendManaged(id);
        backendsTable_->setItem(row, 4, cell(managed ? tr("Romy-managed") : tr("External (observation only)")));

        const QJsonObject summary = connectorSummaryFor(id);
        QString statusText = managed
            ? summary.value(QStringLiteral("connectivity")).toString(tr("unknown"))
            : tr("not queried");
        if (managed) {
            const QString version = summary.value(QStringLiteral("version")).toString();
            const QString readiness = summary.value(QStringLiteral("readiness")).toString();
            if (!version.isEmpty()) {
                statusText += QStringLiteral(" · v") + version;
            } else if (!readiness.isEmpty() && readiness != QStringLiteral("unknown")) {
                statusText += QStringLiteral(" · ") + readiness;
            }
        }
        backendsTable_->setItem(row, 5, cell(statusText));

        backendsTable_->setItem(row, 6, cell(
            backend.value(QStringLiteral("enabled")).toBool() ? tr("Yes") : tr("No")));
        const QString execTarget = backend.value(QStringLiteral("execution_target")).toString(tr("auto"));
        const QString computeTag = backend.value(QStringLiteral("compute_tag")).toString();
        const QString targetDisplay = !computeTag.isEmpty() && computeTag.compare(execTarget, Qt::CaseInsensitive) != 0
            ? tr("%1 (%2)").arg(computeTag, execTarget)
            : (!computeTag.isEmpty() ? computeTag : execTarget);
        backendsTable_->setItem(row, 7, cell(managed ? targetDisplay : tr("—")));
        backendsTable_->setItem(row, 8, cell(
            managed ? backend.value(QStringLiteral("storage_path")).toString(tr("Provider default / not reported"))
                    : tr("Not inspected")));
        if (!managed) {
            backendsTable_->item(row, 4)->setToolTip(
                tr("External service: Romy does not probe, query, inspect or operate non-owned resources."));
        } else if (!backend.value(QStringLiteral("target_verified")).toBool()) {
            backendsTable_->item(row, 7)->setToolTip(
                backend.value(QStringLiteral("target_source")).toString(
                    tr("Execution preference has not been verified by Core.")));
        }
    }

    const QString selectedId = selectedBackendId();
    const bool selectedManaged = isBackendManaged(selectedId);
    editBackendButton_->setEnabled(selectedManaged);
    checkHealthButton_->setEnabled(selectedManaged && isBackendEnabled(selectedId));
    probeBackendButton_->setEnabled(selectedManaged);
    removeBackendButton_->setEnabled(selectedManaged);
}

void MainWindow::refreshDiscoveredTable()
{
    if (!discoveredTable_) {
        return;
    }
    discoveredTable_->setRowCount(discoveredServices_.size());
    for (int row = 0; row < discoveredServices_.size(); ++row) {
        const QJsonObject item = discoveredServices_.at(row).toObject();
        discoveredTable_->setItem(row, 0, cell(item.value(QStringLiteral("kind")).toString()));
        const QString target = !item.value(QStringLiteral("endpoint")).toString().isEmpty()
            ? item.value(QStringLiteral("endpoint")).toString()
            : item.value(QStringLiteral("binary_path")).toString();
        discoveredTable_->setItem(row, 1, cell(target));
        discoveredTable_->setItem(row, 2, cell(item.value(QStringLiteral("ownership")).toString()));
        QString regText = item.value(QStringLiteral("already_registered")).toBool()
            ? tr("Registered (%1)").arg(item.value(QStringLiteral("registered_id")).toString())
            : tr("Observation only");
        if (item.value(QStringLiteral("declined")).toBool()) {
            regText = tr("Declined");
        }
        discoveredTable_->setItem(row, 3, cell(regText));
        discoveredTable_->setItem(row, 4, cell(item.value(QStringLiteral("detail")).toString()));
    }
    if (declineDiscoveredButton_) {
        declineDiscoveredButton_->setEnabled(false);
    }
    if (restoreDiscoveredButton_) {
        restoreDiscoveredButton_->setEnabled(false);
    }
}

QJsonObject MainWindow::connectorSummaryFor(const QString &backendId) const
{
    for (const QJsonValue &value : connectors_) {
        const QJsonObject obj = value.toObject();
        if (obj.value(QStringLiteral("id")).toString() == backendId) {
            return obj;
        }
    }
    return {};
}

bool MainWindow::isBackendEnabled(const QString &backendId) const
{
    for (const QJsonValue &value : backends_) {
        const QJsonObject obj = value.toObject();
        if (obj.value(QStringLiteral("id")).toString() == backendId) {
            return obj.value(QStringLiteral("enabled")).toBool();
        }
    }
    return false;
}

QString MainWindow::selectedBackendId() const
{
    if (!backendsTable_ || backendsTable_->currentRow() < 0) {
        return {};
    }
    const QTableWidgetItem *item = backendsTable_->item(backendsTable_->currentRow(), 0);
    return item ? item->data(Qt::UserRole).toString() : QString();
}

bool MainWindow::isBackendManaged(const QString &backendId) const
{
    if (backendId.isEmpty()) {
        return false;
    }
    for (const QJsonValue &value : runtimeProviders_) {
        const QJsonObject runtime = value.toObject();
        if (runtime.value(QStringLiteral("backend_id")).toString() == backendId) {
            return runtime.value(QStringLiteral("management")).toString()
                == QStringLiteral("managed");
        }
    }
    return false;
}

void MainWindow::openBackendDialog(bool editExisting)
{
    const QString selectedId = editExisting ? selectedBackendId() : QString();
    if (editExisting && !isBackendManaged(selectedId)) {
        return;
    }
    QJsonObject existing;
    if (editExisting) {
        for (const QJsonValue &value : backends_) {
            const QJsonObject candidate = value.toObject();
            if (candidate.value(QStringLiteral("id")).toString() == selectedId) {
                existing = candidate;
                break;
            }
        }
        if (existing.isEmpty()) {
            return;
        }
    }

    QDialog dialog(this);
    dialog.setWindowTitle(editExisting ? tr("Edit backend") : tr("Add backend"));
    dialog.setMinimumWidth(520);
    auto *form = new QFormLayout(&dialog);

    auto *idEdit = new QLineEdit(&dialog);
    idEdit->setPlaceholderText(tr("lowercase-id"));
    idEdit->setValidator(new QRegularExpressionValidator(
        QRegularExpression(QStringLiteral("^[a-z0-9][a-z0-9._-]{0,79}$")), idEdit));
    idEdit->setText(existing.value(QStringLiteral("id")).toString());
    idEdit->setReadOnly(editExisting);

    auto *nameEdit = new QLineEdit(
        existing.value(QStringLiteral("name")).toString(), &dialog);

    auto *providerCombo = new QComboBox(&dialog);
    const QString currentProvider = existing.value(QStringLiteral("provider")).toString();
    bool currentProviderAdded = false;
    for (const QJsonValue &value : providers_) {
        const QJsonObject provider = value.toObject();
        const QString id = provider.value(QStringLiteral("id")).toString();
        const QString status = provider.value(QStringLiteral("status")).toString();
        if (status != QStringLiteral("available") && id != currentProvider) {
            continue;
        }
        QString label = provider.value(QStringLiteral("name")).toString(id);
        label += QStringLiteral(" (") + id + QLatin1Char(')');
        if (status != QStringLiteral("available")) {
            label += tr(" — currently configured, adapter unavailable");
        }
        providerCombo->addItem(label, id);
        if (id == currentProvider) {
            currentProviderAdded = true;
        }
    }
    for (const QJsonValue &value : connectorTypes_) {
        const QJsonObject connector = value.toObject();
        const QString id = connector.value(QStringLiteral("id")).toString();
        if (id.isEmpty()) {
            continue;
        }
        bool alreadyAdded = false;
        for (int index = 0; index < providerCombo->count(); ++index) {
            if (providerCombo->itemData(index).toString() == id) {
                alreadyAdded = true;
                break;
            }
        }
        if (alreadyAdded) {
            continue;
        }
        const QString name = connector.value(QStringLiteral("name")).toString(id);
        providerCombo->addItem(
            tr("%1 (%2) — connector").arg(name, id), id);
        if (id == currentProvider) {
            currentProviderAdded = true;
        }
    }
    if (!currentProviderAdded && !currentProvider.isEmpty()) {
        providerCombo->addItem(
            tr("%1 (currently configured; not reported by Core)").arg(currentProvider),
            currentProvider);
    }

    auto *urlEdit = new QLineEdit(
        existing.value(QStringLiteral("base_url")).toString(), &dialog);
    urlEdit->setPlaceholderText(QStringLiteral("http://127.0.0.1:11434"));

    auto *targetCombo = new QComboBox(&dialog);
    targetCombo->addItem(tr("Automatic"), QStringLiteral("auto"));
    targetCombo->addItem(tr("CPU"), QStringLiteral("cpu"));
    targetCombo->addItem(tr("CUDA (NVIDIA GPU)"), QStringLiteral("cuda"));
    targetCombo->addItem(tr("ROCm (AMD GPU / iGPU)"), QStringLiteral("rocm"));
    targetCombo->addItem(tr("Vulkan (GPU)"), QStringLiteral("vulkan"));
    targetCombo->addItem(tr("Integrated GPU / iGPU"), QStringLiteral("igpu"));
    targetCombo->addItem(tr("Discrete GPU"), QStringLiteral("gpu"));
    targetCombo->addItem(tr("Unverified"), QStringLiteral("unverified"));
    const QString target = existing.value(QStringLiteral("execution_target")).toString(
        QStringLiteral("auto"));
    const int targetIndex = targetCombo->findData(target);
    targetCombo->setCurrentIndex(targetIndex >= 0 ? targetIndex : 0);

    auto *enabledCheck = new QCheckBox(tr("Backend enabled"), &dialog);
    enabledCheck->setChecked(existing.value(QStringLiteral("enabled")).toBool(true));

    auto *note = new QLabel(
        tr("Core validates the provider or connector adapter and endpoint. A connector "
           "may expose read-only inventory or inference without model install/delete "
           "lifecycle support. A configured target is a preference, not proof of "
           "execution on that device. Stop a Romy-managed runtime before changing "
           "its provider, URL or enabled state."),
        &dialog);
    note->setWordWrap(true);

    form->addRow(tr("Backend ID"), idEdit);
    form->addRow(tr("Display name"), nameEdit);
    form->addRow(tr("Provider / connector type"), providerCombo);
    form->addRow(tr("Base URL"), urlEdit);
    form->addRow(tr("Execution target"), targetCombo);
    form->addRow(QString(), enabledCheck);
    form->addRow(note);

    auto *buttons = new QDialogButtonBox(
        QDialogButtonBox::Save | QDialogButtonBox::Cancel, &dialog);
    form->addRow(buttons);
    connect(buttons, &QDialogButtonBox::accepted, &dialog, &QDialog::accept);
    connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);

    if (providerCombo->count() == 0) {
        QMessageBox::warning(this, tr("No provider adapters"),
                             tr("This Romy Core does not report an available provider adapter."));
        return;
    }
    if (dialog.exec() != QDialog::Accepted) {
        return;
    }

    const QString id = idEdit->text().trimmed();
    const QString name = nameEdit->text().trimmed();
    const QString provider = providerCombo->currentData().toString();
    const QString baseUrl = urlEdit->text().trimmed();
    if (id.isEmpty() || name.isEmpty() || provider.isEmpty() || baseUrl.isEmpty()) {
        QMessageBox::warning(this, tr("Incomplete backend"),
                             tr("Backend ID, display name, provider and base URL are required."));
        return;
    }

    QJsonObject body{
        {QStringLiteral("id"), id},
        {QStringLiteral("name"), name},
        {QStringLiteral("provider"), provider},
        {QStringLiteral("base_url"), baseUrl},
        {QStringLiteral("enabled"), enabledCheck->isChecked()},
        {QStringLiteral("execution_target"), targetCombo->currentData().toString()}
    };

    if (editExisting) {
        apiClient_.putJson(QStringLiteral("backends/") + selectedId, body);
    } else {
        apiClient_.postJson(QStringLiteral("backends"), body);
    }
}

void MainWindow::removeSelectedBackend()
{
    const QString id = selectedBackendId();
    if (id.isEmpty() || !isBackendManaged(id)) {
        return;
    }

    const auto answer = QMessageBox::question(
        this, tr("Remove backend"),
        tr("Remove the backend registration '%1' from Romy Core?\n\n"
           "This does not delete model files or stop an external provider service. "
           "Core will refuse removal while the backend is assigned, has active jobs "
           "or has a running Romy-managed runtime.").arg(id),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer == QMessageBox::Yes) {
        apiClient_.deleteJson(QStringLiteral("backends/") + id);
    }
}

void MainWindow::probeSelectedBackend()
{
    const QString id = selectedBackendId();
    if (!id.isEmpty() && isBackendManaged(id)) {
        statusBar()->showMessage(tr("Probing managed backend %1…").arg(id));
        apiClient_.getJson(QStringLiteral("backends/") + id + QStringLiteral("/probe"));
    }
}

void MainWindow::checkSelectedConnectorHealth()
{
    const QString id = selectedBackendId();
    if (!id.isEmpty() && isBackendManaged(id) && isBackendEnabled(id)) {
        statusBar()->showMessage(tr("Checking connector health for %1…").arg(id));
        apiClient_.postJson(QStringLiteral("connectors/") + id + QStringLiteral("/health"), {});
    }
}

void MainWindow::scanLocalServices()
{
    statusBar()->showMessage(tr("Passively observing local ports and binaries…"));
    apiClient_.getJson(QStringLiteral("connectors/discover"));
}

void MainWindow::declineSelectedDiscovered()
{
    const int row = discoveredTable_ ? discoveredTable_->currentRow() : -1;
    if (row < 0 || row >= discoveredServices_.size()) {
        return;
    }
    const QJsonObject item = discoveredServices_.at(row).toObject();
    const QString cid = item.value(QStringLiteral("candidate_id")).toString();
    if (cid.isEmpty()) {
        return;
    }
    const QString target = !item.value(QStringLiteral("endpoint")).toString().isEmpty()
        ? item.value(QStringLiteral("endpoint")).toString()
        : item.value(QStringLiteral("binary_path")).toString();
    QJsonObject body;
    body.insert(QStringLiteral("candidate_id"), cid);
    body.insert(QStringLiteral("kind"), item.value(QStringLiteral("kind")).toString());
    body.insert(QStringLiteral("label"), target);
    body.insert(QStringLiteral("reason"), QStringLiteral("User declined passive observation offer in Romy Manager"));
    apiClient_.postJson(QStringLiteral("manage/imports/decline"), body);
}

void MainWindow::restoreSelectedDiscovered()
{
    const int row = discoveredTable_ ? discoveredTable_->currentRow() : -1;
    if (row < 0 || row >= discoveredServices_.size()) {
        return;
    }
    const QJsonObject item = discoveredServices_.at(row).toObject();
    const QString cid = item.value(QStringLiteral("candidate_id")).toString();
    if (cid.isEmpty()) {
        return;
    }
    apiClient_.deleteJson(QStringLiteral("manage/imports/decline/")
                          + QString::fromUtf8(QUrl::toPercentEncoding(cid)));
}

void MainWindow::saveStorageSettings()
{
    if (storageSettings_.isEmpty()) {
        QMessageBox::warning(this, tr("Storage not loaded"),
                             tr("Read the current Core storage settings before saving."));
        return;
    }

    QJsonObject updated = storageSettings_;
    auto updatePath = [&updated](const QString &key, const QLineEdit *edit) {
        QJsonObject directory = updated.value(key).toObject();
        directory.insert(QStringLiteral("path"), edit->text().trimmed());
        updated.insert(key, directory);
    };

    updatePath(QStringLiteral("fast_workspace"), fastWorkspacePathEdit_);
    updatePath(QStringLiteral("render_staging"), renderStagingPathEdit_);
    updatePath(QStringLiteral("projects"), projectsPathEdit_);
    updatePath(QStringLiteral("document_intake"), documentIntakePathEdit_);

    QJsonObject archive = updated.value(QStringLiteral("asset_archive")).toObject();
    archive.insert(QStringLiteral("path"), assetArchivePathEdit_->text().trimmed());
    archive.insert(QStringLiteral("enabled"), assetArchiveEnabledCheck_->isChecked());
    updated.insert(QStringLiteral("asset_archive"), archive);
    updated.insert(QStringLiteral("stage_archive_on_demand"),
                   stageArchiveOnDemandCheck_->isChecked());
    updated.insert(QStringLiteral("staging_cleanup_policy"),
                   stagingCleanupPolicyCombo_->currentData().toString());

    apiClient_.putJson(QStringLiteral("settings/storage"), updated);
}

void MainWindow::saveModelStorageSettings()
{
    if (modelStorageSettings_.isEmpty()) {
        QMessageBox::warning(this, tr("Model storage not loaded"),
                             tr("Read the current model-storage settings before saving."));
        return;
    }

    const QString path = modelStorageRootEdit_->text().trimmed();
    if (path.isEmpty()) {
        QMessageBox::warning(this, tr("Model root required"),
                             tr("Choose a model-storage root directory."));
        return;
    }

    QJsonObject updated = modelStorageSettings_;
    QJsonObject root = updated.value(QStringLiteral("root")).toObject();
    root.insert(QStringLiteral("path"), path);
    root.insert(QStringLiteral("enabled"), true);
    updated.insert(QStringLiteral("root"), root);
    apiClient_.putJson(QStringLiteral("settings/model-storage"), updated);
}

void MainWindow::prepareModelStorage()
{
    const QString configuredRoot = modelStorageSettings_.value(QStringLiteral("root"))
                                       .toObject().value(QStringLiteral("path")).toString();
    if (modelStorageRootEdit_->text().trimmed() != configuredRoot) {
        QMessageBox::information(
            this, tr("Save model root first"),
            tr("The model-root field has unsaved changes. Save the model root and "
               "review its diagnostics before preparing directories."));
        return;
    }

    const auto answer = QMessageBox::warning(
        this, tr("Prepare model directories"),
        tr("Romy Core will create the configured model root and enabled writable "
           "provider-store directories. Existing files will not be moved or deleted.\n\n"
           "Only continue after checking the selected volume and path."),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer == QMessageBox::Yes) {
        apiClient_.postJson(QStringLiteral("settings/model-storage/prepare"),
                            QJsonObject{{QStringLiteral("approved"), true}});
    }
}

void MainWindow::refreshStorageDiagnostics()
{
    apiClient_.getJson(QStringLiteral("settings/storage/diagnostics"));
}

void MainWindow::refreshModelStorageDiagnostics()
{
    apiClient_.getJson(QStringLiteral("settings/model-storage/diagnostics"));
    apiClient_.getJson(QStringLiteral("settings/model-storage/discovery"));
}

void MainWindow::handleApiResponse(const QString &endpoint,
                                   const QJsonObject &response)
{
    if (endpoint == QStringLiteral("health")) {
        checkConnectionButton_->setEnabled(true);
        if (response.value(QStringLiteral("service")).toString()
            != QStringLiteral("romy-core")) {
            showConnectionFailure(
                tr("The endpoint responded, but it is not the Romy Core service."));
            return;
        }
        showHealth(response);
        refreshOverview();
        if (mainStack_) {
            navigateTo(mainStack_->currentIndex());
        }
        return;
    }

    if (endpoint == QStringLiteral("providers")) {
        providers_ = response.value(QStringLiteral("providers")).toArray();
        populateModelTargetBackends();
        return;
    }

    if (endpoint == QStringLiteral("connector-types")) {
        connectorTypes_ = response.value(QStringLiteral("connector_types")).toArray();
        return;
    }

    if (endpoint == QStringLiteral("connectors")) {
        connectors_ = response.value(QStringLiteral("connectors")).toArray();
        refreshBackendTable();
        return;
    }

    if (endpoint == QStringLiteral("connectors/discover")) {
        discoveredServices_ = response.value(QStringLiteral("discovered")).toArray();
        refreshDiscoveredTable();
        statusBar()->showMessage(
            tr("Local scan complete: %1 service(s) found").arg(discoveredServices_.size()),
            6000);
        return;
    }

    if (endpoint == QStringLiteral("manage/imports/decline")
        || endpoint.startsWith(QStringLiteral("manage/imports/decline/"))) {
        if (!discoveredServices_.isEmpty()) {
            apiClient_.getJson(QStringLiteral("connectors/discover"));
        }
        return;
    }

    if (endpoint.startsWith(QStringLiteral("connectors/"))
        && endpoint.endsWith(QStringLiteral("/health"))) {
        const QJsonObject obs = response.value(QStringLiteral("observation")).toObject();
        const QString id = obs.value(QStringLiteral("instance_id")).toString();
        const QString conn = obs.value(QStringLiteral("connectivity")).toString();
        const QString ver = obs.value(QStringLiteral("version")).toString();
        const QString detail = obs.value(QStringLiteral("detail")).toString();
        QString msg = tr("Health check %1: %2").arg(id, conn);
        if (!ver.isEmpty()) {
            msg += tr(" (v%1)").arg(ver);
        } else if (!detail.isEmpty()) {
            msg += tr(" — %1").arg(detail);
        }
        statusBar()->showMessage(msg, 7000);
        apiClient_.getJson(QStringLiteral("connectors"));
        return;
    }

    if (endpoint == QStringLiteral("backends")) {
        if (response.contains(QStringLiteral("backends"))) {
            backends_ = response.value(QStringLiteral("backends")).toArray();
            refreshBackendTable();
            int enabled = 0;
            for (const QJsonValue &value : backends_) {
                if (value.toObject().value(QStringLiteral("enabled")).toBool()) {
                    ++enabled;
                }
            }
            backendsSummaryLabel_->setText(
                tr("%1 configured · %2 enabled").arg(backends_.size()).arg(enabled));
            populateModelTargetBackends();
        } else {
            statusBar()->showMessage(tr("Backend registered"), 5000);
            apiClient_.getJson(QStringLiteral("backends"));
            apiClient_.getJson(QStringLiteral("connectors"));
            if (!discoveredServices_.isEmpty()) {
                apiClient_.getJson(QStringLiteral("connectors/discover"));
            }
        }
        return;
    }

    if (endpoint.endsWith(QStringLiteral("/models/install"))) {
        const QJsonObject job = response.value(QStringLiteral("job")).toObject();
        statusBar()->showMessage(
            tr("Model download queued (%1)").arg(job.value(QStringLiteral("id")).toString()), 7000);
        refreshModelJobs();
        return;
    }

    if (endpoint.endsWith(QStringLiteral("/models/delete"))) {
        statusBar()->showMessage(
            tr("Model removal completed: %1").arg(response.value(QStringLiteral("deleted_model")).toString()),
            7000);
        refreshInstalledModels();
        refreshUnifiedModelCatalogue();
        return;
    }

    if (endpoint.startsWith(QStringLiteral("jobs/"))) {
        statusBar()->showMessage(tr("Model job cancellation accepted"), 5000);
        refreshModelJobs();
        return;
    }

    if (endpoint.startsWith(QStringLiteral("backends/"))) {
        if (response.contains(QStringLiteral("probe"))) {
            const QJsonObject probe = response.value(QStringLiteral("probe")).toObject();
            const QJsonObject backend = probe.value(QStringLiteral("backend")).toObject();
            const QJsonObject observation =
                probe.value(QStringLiteral("execution_observation")).toObject();
            const QJsonObject assessment =
                probe.value(QStringLiteral("target_assessment")).toObject();
            QStringList details;
            details << tr("Backend: %1").arg(
                backend.value(QStringLiteral("name")).toString(
                    endpoint.section(QLatin1Char('/'), 1, 1)));
            details << tr("Reachable: %1").arg(
                probe.value(QStringLiteral("reachable")).toBool() ? tr("Yes") : tr("No"));
            details << tr("Provider version: %1").arg(
                probe.value(QStringLiteral("version")).toString(tr("Not reported")));
            details << tr("Installed models: %1").arg(
                probe.value(QStringLiteral("installed_models")).toInt());
            details << tr("Device observation: %1").arg(
                observation.value(QStringLiteral("status")).toString(tr("Unavailable")));
            details << tr("Target assessment: %1").arg(
                assessment.value(QStringLiteral("status")).toString(tr("Unverified")));
            const QString reason = assessment.value(QStringLiteral("reason")).toString();
            if (!reason.isEmpty()) {
                details << reason;
            }
            const QString error = probe.value(QStringLiteral("error")).toString();
            if (!error.isEmpty()) {
                details << tr("Probe detail: %1").arg(error);
            }
            QMessageBox::information(this, tr("Backend probe"), details.join(QLatin1Char('\n')));
            apiClient_.getJson(QStringLiteral("backends"));
        } else {
            statusBar()->showMessage(tr("Backend change saved"), 5000);
            apiClient_.getJson(QStringLiteral("backends"));
        }
        return;
    }

    if (endpoint == QStringLiteral("models")) {
        installedModelBackends_ = response.value(QStringLiteral("backends")).toArray();
        populateInstalledModels();
        return;
    }

    if (endpoint == QStringLiteral("models/catalog")) {
        unifiedModelCatalogue_ = response.value(QStringLiteral("catalogue")).toObject();
        populateUnifiedModelCatalogue();
        const QString summary = response.value(QStringLiteral("summary")).toString();
        if (!summary.isEmpty()) {
            statusBar()->showMessage(summary, 6000);
        }
        return;
    }

    if (endpoint == QStringLiteral("catalog/ollama/search")) {
        libraryResults_ = response.value(QStringLiteral("results")).toArray();
        populateLibraryResults();
        statusBar()->showMessage(
            tr("%1 Library result(s)").arg(libraryResults_.size()), 5000);
        return;
    }

    if (endpoint == QStringLiteral("system/hardware")) {
        const QJsonObject hardware = response.value(QStringLiteral("hardware")).toObject();
        const QJsonObject cpu = hardware.value(QStringLiteral("cpu")).toObject();
        const QJsonObject memory = hardware.value(QStringLiteral("memory")).toObject();
        const int gpuCount = hardware.value(QStringLiteral("gpus")).toArray().size();
        const QString cpuModel = cpu.value(QStringLiteral("model")).toString(
            cpu.value(QStringLiteral("architecture")).toString(tr("CPU details unavailable")));
        const int logicalCpus = cpu.value(QStringLiteral("logical_cpus")).toInt();
        const double memoryGiB = memory.value(QStringLiteral("total_bytes")).toDouble()
            / (1024.0 * 1024.0 * 1024.0);

        hardwareSummaryLabel_->setText(
            tr("%1\n%2 logical CPUs · %3 GPU entries\n%4 GiB system memory")
                .arg(cpuModel)
                .arg(logicalCpus)
                .arg(gpuCount)
                .arg(memoryGiB, 0, 'f', 1));
        return;
    }

    if (endpoint == QStringLiteral("runtime")) {
        const QJsonObject runtime = response.value(QStringLiteral("runtime")).toObject();
        const QJsonArray providers = runtime.value(QStringLiteral("providers")).toArray();
        int managed = 0;
        int external = 0;
        for (const QJsonValue &value : providers) {
            const QString management = value.toObject()
                                           .value(QStringLiteral("management")).toString();
            if (management == QStringLiteral("managed")) {
                ++managed;
            } else if (management == QStringLiteral("external")) {
                ++external;
            }
        }
        runtimeProviders_ = providers;
        runtimeSummaryLabel_->setText(
            tr("Mode: %1\n%2 Romy-managed · %3 external (awareness only)")
                .arg(runtime.value(QStringLiteral("mode")).toString(tr("unknown")))
                .arg(managed)
                .arg(external));
        refreshBackendTable();
        populateModelTargetBackends();
        return;
    }

    if (endpoint == QStringLiteral("jobs")) {
        const QJsonArray jobs = response.value(QStringLiteral("jobs")).toArray();
        int active = 0;
        int failed = 0;
        for (const QJsonValue &value : jobs) {
            const QString status = value.toObject()
                                       .value(QStringLiteral("status")).toString();
            if (status == QStringLiteral("queued")
                || status == QStringLiteral("running")
                || status == QStringLiteral("cancelling")) {
                ++active;
            } else if (status == QStringLiteral("failed")) {
                ++failed;
            }
        }
        jobsSummaryLabel_->setText(
            tr("%1 recent entries · %2 active · %3 failed")
                .arg(jobs.size())
                .arg(active)
                .arg(failed));
        modelJobs_ = jobs;
        if (modelJobsTable_) {
            populateModelJobs();
        }
        return;
    }

    if (endpoint == QStringLiteral("settings/storage")) {
        storageSettings_ = response.value(QStringLiteral("storage")).toObject();
        setStorageFields(storageSettings_);
        const QString message = response.value(QStringLiteral("message")).toString();
        if (!message.isEmpty()) {
            statusBar()->showMessage(message, 7000);
            refreshStorageDiagnostics();
        }
        return;
    }

    if (endpoint == QStringLiteral("settings/storage/diagnostics")) {
        populateStorageDiagnostics(response);
        return;
    }

    if (endpoint == QStringLiteral("settings/model-storage")) {
        modelStorageSettings_ = response.value(QStringLiteral("model_storage")).toObject();
        suggestedProviderPaths_ =
            response.value(QStringLiteral("suggested_provider_paths")).toObject();
        const QJsonObject root = modelStorageSettings_.value(QStringLiteral("root")).toObject();
        modelStorageRootEdit_->setText(root.value(QStringLiteral("path")).toString());
        populateModelStores();
        const QString message = response.value(QStringLiteral("message")).toString();
        if (!message.isEmpty()) {
            statusBar()->showMessage(message, 7000);
            apiClient_.getJson(QStringLiteral("settings/model-storage"));
            refreshModelStorageDiagnostics();
        }
        return;
    }

    if (endpoint == QStringLiteral("settings/model-storage/diagnostics")) {
        modelStorageDiagnosticsView_->setPlainText(QString::fromUtf8(
            QJsonDocument(response.value(QStringLiteral("diagnostics")).toObject())
                .toJson(QJsonDocument::Indented)));
        return;
    }

    if (endpoint == QStringLiteral("settings/model-storage/discovery")) {
        modelStoreDiscoveryView_->setPlainText(QString::fromUtf8(
            QJsonDocument(response.value(QStringLiteral("discovery")).toObject())
                .toJson(QJsonDocument::Indented)));
        return;
    }

    if (endpoint == QStringLiteral("settings/model-storage/prepare")) {
        const QJsonArray created = response.value(QStringLiteral("created")).toArray();
        QStringList paths;
        for (const QJsonValue &value : created) {
            paths.append(value.toString());
        }
        QMessageBox::information(
            this, tr("Model storage prepared"),
            paths.isEmpty() ? tr("Core reports that the configured model directories are ready.")
                            : tr("Created directories:\n%1").arg(paths.join(QLatin1Char('\n'))));
        refreshModelStorageDiagnostics();
    }
}

void MainWindow::handleApiFailure(const QString &endpoint, const QString &message)
{
    if (endpoint == QStringLiteral("health")) {
        showConnectionFailure(message);
        return;
    }

    if (endpoint == QStringLiteral("system/hardware")) {
        hardwareSummaryLabel_->setText(tr("Unavailable: %1").arg(message));
    } else if (endpoint == QStringLiteral("backends")) {
        backendsSummaryLabel_->setText(tr("Unavailable: %1").arg(message));
        statusBar()->showMessage(message);
    } else if (endpoint == QStringLiteral("runtime")) {
        runtimeSummaryLabel_->setText(tr("Unavailable: %1").arg(message));
    } else if (endpoint == QStringLiteral("jobs")) {
        jobsSummaryLabel_->setText(tr("Unavailable: %1").arg(message));
    } else if (endpoint == QStringLiteral("providers")) {
        statusBar()->showMessage(tr("Provider adapter list unavailable: %1").arg(message));
    } else if (endpoint == QStringLiteral("models")) {
        installedModelsTable_->setRowCount(1);
        installedModelsTable_->setItem(0, 0, cell(tr("Inventory unavailable")));
        installedModelsTable_->setItem(0, 2, cell(message));
    } else if (endpoint == QStringLiteral("models/catalog")) {
        unifiedCatalogueTable_->setRowCount(1);
        unifiedCatalogueTable_->setItem(0, 0, cell(tr("Catalogue unavailable")));
        unifiedCatalogueTable_->setItem(0, 5, cell(message));
    } else if (endpoint == QStringLiteral("catalog/ollama/search")) {
        libraryResultsTable_->setRowCount(1);
        libraryResultsTable_->setItem(0, 0, cell(tr("Search failed")));
        libraryResultsTable_->setItem(0, 1, cell(message));
    } else if (endpoint == QStringLiteral("jobs")) {
        statusBar()->showMessage(tr("Model job history unavailable: %1").arg(message));
    } else if (endpoint.startsWith(QStringLiteral("jobs/"))) {
        QMessageBox::warning(this, tr("Model job operation failed"), message);
    } else if (endpoint.startsWith(QStringLiteral("backends/"))) {
        QMessageBox::warning(this, tr("Backend operation failed"), message);
        statusBar()->showMessage(message);
    } else if (endpoint == QStringLiteral("settings/storage")) {
        QMessageBox::warning(this, tr("Storage settings"), message);
    } else if (endpoint == QStringLiteral("settings/storage/diagnostics")) {
        storageDiagnosticsTable_->setRowCount(1);
        storageDiagnosticsTable_->setItem(0, 0, cell(tr("Diagnostics unavailable")));
        storageDiagnosticsTable_->setItem(0, 9, cell(message));
    } else if (endpoint == QStringLiteral("settings/model-storage")) {
        QMessageBox::warning(this, tr("Model storage settings"), message);
    } else if (endpoint.startsWith(QStringLiteral("settings/model-storage/"))) {
        modelStorageDiagnosticsView_->setPlainText(message);
        modelStoreDiscoveryView_->setPlainText(message);
    } else {
        statusBar()->showMessage(message);
    }
}

void MainWindow::showHealth(const QJsonObject &response)
{
    connectionStateLabel_->setText(tr("Connected"));
    serviceLabel_->setText(response.value(QStringLiteral("service")).toString());

    const int apiVersion = response.value(QStringLiteral("api_version")).toInt();
    apiVersionLabel_->setText(QStringLiteral("v%1").arg(apiVersion));

    const QString timestamp = response.value(QStringLiteral("time")).toString();
    QDateTime checkedAt = QDateTime::fromString(timestamp, Qt::ISODateWithMs);
    if (!checkedAt.isValid()) {
        checkedAt = QDateTime::fromString(timestamp, Qt::ISODate);
    }

    checkedAtLabel_->setText(checkedAt.isValid()
        ? checkedAt.toLocalTime().toString(Qt::ISODate)
        : timestamp);
    if (connectionDrawer_) {
        connectionDrawer_->setVisible(false);
    }
    statusBar()->showMessage(tr("Connected to Romy Core"), 5000);
}

void MainWindow::showConnectionFailure(const QString &message)
{
    checkConnectionButton_->setEnabled(true);
    connectionStateLabel_->setText(tr("Unavailable"));
    if (connectionDrawer_) {
        connectionDrawer_->setVisible(true);
    }
    serviceLabel_->setText(tr("—"));
    apiVersionLabel_->setText(tr("—"));
    checkedAtLabel_->setText(tr("—"));
    hardwareSummaryLabel_->setText(tr("Not available"));
    backendsSummaryLabel_->setText(tr("Not available"));
    runtimeSummaryLabel_->setText(tr("Not available"));
    jobsSummaryLabel_->setText(tr("Not available"));
    statusBar()->showMessage(message);

    // Behave like a proper first-run application installer when Romy Core is
    // not yet installed/running and romy-provision is available locally.
    if (!installerPromptedOnStartup_ && !InstallerWizardDialog::findProvisionBinary().isEmpty()) {
        installerPromptedOnStartup_ = true;
        QTimer::singleShot(150, this, &MainWindow::openEnvironmentInstaller);
    }
}

void MainWindow::setStorageFields(const QJsonObject &storage)
{
    const auto pathFor = [&storage](const QString &key) {
        return storage.value(key).toObject().value(QStringLiteral("path")).toString();
    };

    fastWorkspacePathEdit_->setText(pathFor(QStringLiteral("fast_workspace")));
    renderStagingPathEdit_->setText(pathFor(QStringLiteral("render_staging")));
    projectsPathEdit_->setText(pathFor(QStringLiteral("projects")));
    documentIntakePathEdit_->setText(pathFor(QStringLiteral("document_intake")));

    const QJsonObject archive = storage.value(QStringLiteral("asset_archive")).toObject();
    assetArchivePathEdit_->setText(archive.value(QStringLiteral("path")).toString());
    assetArchiveEnabledCheck_->setChecked(archive.value(QStringLiteral("enabled")).toBool());
    assetArchivePathEdit_->setEnabled(assetArchiveEnabledCheck_->isChecked());

    stageArchiveOnDemandCheck_->setChecked(
        storage.value(QStringLiteral("stage_archive_on_demand")).toBool());
    const QString policy = storage.value(QStringLiteral("staging_cleanup_policy")).toString(
        QStringLiteral("manual"));
    const int policyIndex = stagingCleanupPolicyCombo_->findData(policy);
    stagingCleanupPolicyCombo_->setCurrentIndex(policyIndex >= 0 ? policyIndex : 0);

    const QJsonObject legacyKb = storage.value(QStringLiteral("knowledge_base")).toObject();
    const QString legacyPath = legacyKb.value(QStringLiteral("path")).toString();
    knowledgeLegacyPathLabel_->setText(
        legacyPath.isEmpty()
            ? tr("Knowledge Library path: not set in the legacy Core field.")
            : tr("Legacy Knowledge Library migration path: %1. The active Library store is configured separately.")
                  .arg(legacyPath));
}

void MainWindow::populateStorageDiagnostics(const QJsonObject &response)
{
    const QJsonArray checked = response.value(QStringLiteral("diagnostics")).toObject()
                                   .value(QStringLiteral("checked")).toArray();
    storageDiagnosticsTable_->setRowCount(checked.size());
    for (int row = 0; row < checked.size(); ++row) {
        const QJsonObject item = checked.at(row).toObject();
        const QString rawLabel = item.value(QStringLiteral("label")).toString();
        const QString locationLabel =
            (rawLabel.compare(QStringLiteral("Knowledge base"), Qt::CaseInsensitive) == 0)
            ? tr("Legacy Knowledge Base (migration only)")
            : rawLabel;
        storageDiagnosticsTable_->setItem(row, 0, cell(locationLabel));
        storageDiagnosticsTable_->setItem(row, 1, cell(item.value(QStringLiteral("path")).toString()));
        storageDiagnosticsTable_->setItem(row, 2, cell(
            item.value(QStringLiteral("enabled")).toBool() ? tr("Yes") : tr("No")));
        storageDiagnosticsTable_->setItem(row, 3, cell(
            item.value(QStringLiteral("exists")).toBool() ? tr("Yes") : tr("No")));
        storageDiagnosticsTable_->setItem(row, 4, cell(
            item.value(QStringLiteral("writable")).toBool() ? tr("Yes") : tr("No")));
        storageDiagnosticsTable_->setItem(row, 5, cell(item.value(QStringLiteral("mount_point")).toString()));
        storageDiagnosticsTable_->setItem(row, 6, cell(item.value(QStringLiteral("filesystem")).toString()));
        storageDiagnosticsTable_->setItem(row, 7, cell(
            formatBytes(item.value(QStringLiteral("total_bytes")).toDouble())));
        storageDiagnosticsTable_->setItem(row, 8, cell(
            formatBytes(item.value(QStringLiteral("available_bytes")).toDouble())));
        storageDiagnosticsTable_->setItem(row, 9, cell(item.value(QStringLiteral("warning")).toString()));
    }
}

void MainWindow::populateModelStores()
{
    const QJsonArray stores = modelStorageSettings_.value(QStringLiteral("stores")).toArray();
    QStringList configuredProviders;
    modelStoresTable_->setRowCount(0);

    for (const QJsonValue &value : stores) {
        const QJsonObject store = value.toObject();
        const int row = modelStoresTable_->rowCount();
        modelStoresTable_->insertRow(row);
        const QString provider = store.value(QStringLiteral("provider")).toString();
        configuredProviders.append(provider);
        modelStoresTable_->setItem(row, 0, cell(provider));
        modelStoresTable_->setItem(row, 1, cell(store.value(QStringLiteral("label")).toString()));
        modelStoresTable_->setItem(row, 2, cell(store.value(QStringLiteral("path")).toString()));
        modelStoresTable_->setItem(row, 3, cell(
            store.value(QStringLiteral("managed")).toBool() ? tr("Managed") : tr("External")));
        modelStoresTable_->setItem(row, 4, cell(
            store.value(QStringLiteral("enabled")).toBool() ? tr("Yes") : tr("No")));
        modelStoresTable_->setItem(row, 5, cell(
            store.value(QStringLiteral("read_only")).toBool() ? tr("Yes") : tr("No")));
    }

    for (auto it = suggestedProviderPaths_.constBegin();
         it != suggestedProviderPaths_.constEnd(); ++it) {
        if (configuredProviders.contains(it.key())) {
            continue;
        }
        const int row = modelStoresTable_->rowCount();
        modelStoresTable_->insertRow(row);
        modelStoresTable_->setItem(row, 0, cell(it.key()));
        modelStoresTable_->setItem(row, 1, cell(tr("Suggested provider path")));
        modelStoresTable_->setItem(row, 2, cell(it.value().toString()));
        modelStoresTable_->setItem(row, 3, cell(tr("Derived from model root")));
        modelStoresTable_->setItem(row, 4, cell(tr("Not registered")));
        modelStoresTable_->setItem(row, 5, cell(tr("—")));
    }
}
