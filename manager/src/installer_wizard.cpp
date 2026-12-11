#include "installer_wizard.h"

#include <QAbstractItemView>
#include <QCheckBox>
#include <QColor>
#include <QComboBox>
#include <QCoreApplication>
#include <QDir>
#include <QFile>
#include <QFileDialog>
#include <QFileInfo>
#include <QFormLayout>
#include <QFrame>
#include <QGroupBox>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QProcess>
#include <QPushButton>
#include <QRadioButton>
#include <QScrollArea>
#include <QSpinBox>
#include <QStackedWidget>
#include <QStandardPaths>
#include <QTableWidget>
#include <QTemporaryFile>
#include <QVBoxLayout>

namespace {

QTableWidgetItem *roItem(const QString &text)
{
    auto *item = new QTableWidgetItem(text);
    item->setFlags(item->flags() & ~Qt::ItemIsEditable);
    return item;
}

QString fmtBytes(double bytes)
{
    if (bytes <= 0.0) {
        return QStringLiteral("—");
    }
    constexpr double gib = 1024.0 * 1024.0 * 1024.0;
    constexpr double tib = gib * 1024.0;
    if (bytes >= tib) {
        return QStringLiteral("%1 TiB").arg(bytes / tib, 0, 'f', 2);
    }
    return QStringLiteral("%1 GiB").arg(bytes / gib, 0, 'f', 1);
}

} // namespace

QString InstallerWizardDialog::findProvisionBinary()
{
    const QString beside = QDir(QCoreApplication::applicationDirPath())
        .filePath(QStringLiteral("romy-provision"));
    if (QFileInfo::exists(beside) && QFileInfo(beside).isExecutable()) {
        return beside;
    }
    const QString inPath = QStandardPaths::findExecutable(QStringLiteral("romy-provision"));
    if (!inPath.isEmpty()) {
        return inPath;
    }
    if (QFileInfo::exists(QStringLiteral("/usr/bin/romy-provision"))) {
        return QStringLiteral("/usr/bin/romy-provision");
    }
    return QString();
}

InstallerWizardDialog::InstallerWizardDialog(CoreApiClient *api, QWidget *parent)
    : QDialog(parent)
    , api_(api)
    , provisionBinary_(findProvisionBinary())
{
    setWindowTitle(tr("Romy Setup Wizard"));
    setMinimumSize(860, 640);
    resize(960, 720);

    buildUi();
    updateStepUi();
    if (api_) {
        connect(api_, &CoreApiClient::requestSucceeded, this, &InstallerWizardDialog::handleCoreResponse);
        connect(api_, &CoreApiClient::requestFailed, this, &InstallerWizardDialog::handleCoreFailure);
    }
    runInspect();
}

InstallerWizardDialog::~InstallerWizardDialog()
{
    if (activeProc_) {
        activeProc_->kill();
        activeProc_->waitForFinished(1000);
    }
    if (!lastPlanFilePath_.isEmpty()) {
        QFile::remove(lastPlanFilePath_);
    }
}

void InstallerWizardDialog::buildUi()
{
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(18, 16, 18, 14);
    root->setSpacing(10);

    stepHeaderLabel_ = new QLabel(this);
    stepHeaderLabel_->setObjectName(QStringLiteral("heroTitle"));
    stepHeaderLabel_->setWordWrap(true);

    stepSubLabel_ = new QLabel(this);
    stepSubLabel_->setWordWrap(true);
    stepSubLabel_->setStyleSheet(QStringLiteral("color: #94a3b8;"));

    root->addWidget(stepHeaderLabel_);
    root->addWidget(stepSubLabel_);

    auto *sep = new QFrame(this);
    sep->setFrameShape(QFrame::HLine);
    sep->setStyleSheet(QStringLiteral("color: #1e293b;"));
    root->addWidget(sep);

    steps_ = new QStackedWidget(this);
    steps_->addWidget(buildStep1Inspect());
    steps_->addWidget(buildStep2Storage());
    steps_->addWidget(buildStep3MemoryAndConf());
    steps_->addWidget(buildStep4Review());
    steps_->addWidget(buildStep5Result());
    root->addWidget(steps_, 1);

    statusLabel_ = new QLabel(tr("Inspecting local system…"), this);
    statusLabel_->setWordWrap(true);
    statusLabel_->setStyleSheet(QStringLiteral("color: #94a3b8;"));
    root->addWidget(statusLabel_);

    auto *footer = new QHBoxLayout;
    cancelButton_ = new QPushButton(tr("Cancel"), this);
    backButton_ = new QPushButton(tr("← Back"), this);
    nextButton_ = new QPushButton(tr("Next →"), this);
    nextButton_->setObjectName(QStringLiteral("primaryBtn"));

    footer->addWidget(cancelButton_);
    footer->addStretch(1);
    footer->addWidget(backButton_);
    footer->addWidget(nextButton_);
    root->addLayout(footer);

    connect(cancelButton_, &QPushButton::clicked, this, &QDialog::reject);
    connect(backButton_, &QPushButton::clicked, this, &InstallerWizardDialog::goBack);
    connect(nextButton_, &QPushButton::clicked, this, &InstallerWizardDialog::goNextOrInstall);
}

QWidget *InstallerWizardDialog::buildStep1Inspect()
{
    auto *page = new QWidget(this);
    auto *layout = new QVBoxLayout(page);
    layout->setContentsMargins(0, 4, 0, 4);
    layout->setSpacing(10);

    auto *intro = new QLabel(
        tr("This installer sets up Romy's dedicated system identity (romycore:romycore), storage layout, "
           "volatile RAM working-memory tier, /etc/romycore.conf + /etc/romycore.d/ configuration hierarchy, "
           "and portable romy.service — then verifies everything before completing."),
        page);
    intro->setWordWrap(true);
    layout->addWidget(intro);

    auto *statusBox = new QGroupBox(tr("Current Environment Status"), page);
    auto *statusLayout = new QVBoxLayout(statusBox);

    statusTable_ = new QTableWidget(statusBox);
    statusTable_->setColumnCount(3);
    statusTable_->setHorizontalHeaderLabels({tr("Component"), tr("Status"), tr("Details")});
    statusTable_->setSelectionMode(QAbstractItemView::NoSelection);
    statusTable_->setEditTriggers(QAbstractItemView::NoEditTriggers);
    statusTable_->setAlternatingRowColors(true);
    statusTable_->verticalHeader()->setVisible(false);
    statusTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    statusTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    statusTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::Stretch);
    statusTable_->setMinimumHeight(210);
    statusLayout->addWidget(statusTable_);

    auto *row = new QHBoxLayout;
    hostRamLabel_ = new QLabel(tr("Detected RAM: scanning…"), statusBox);
    hostRamLabel_->setStyleSheet(QStringLiteral("font-weight: 600; color: #38bdf8;"));
    rescanButton_ = new QPushButton(tr("Re-scan System"), statusBox);
    connect(rescanButton_, &QPushButton::clicked, this, &InstallerWizardDialog::runInspect);
    row->addWidget(hostRamLabel_, 1);
    row->addWidget(rescanButton_);
    statusLayout->addLayout(row);

    inspectNotesLabel_ = new QLabel(statusBox);
    inspectNotesLabel_->setWordWrap(true);
    inspectNotesLabel_->setStyleSheet(QStringLiteral("color: #fbbf24;"));
    inspectNotesLabel_->setVisible(false);
    statusLayout->addWidget(inspectNotesLabel_);

    layout->addWidget(statusBox, 1);
    return page;
}

QWidget *InstallerWizardDialog::buildStep2Storage()
{
    auto *scroll = new QScrollArea(this);
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);

    auto *page = new QWidget(scroll);
    auto *layout = new QVBoxLayout(page);
    layout->setContentsMargins(0, 4, 8, 4);
    layout->setSpacing(10);

    auto *scopeBox = new QGroupBox(tr("Installation Scope && Primary Storage Root"), page);
    auto *scopeForm = new QFormLayout(scopeBox);

    scopeCombo_ = new QComboBox(scopeBox);
    scopeCombo_->addItem(tr("System-wide service (romycore:romycore — recommended; supports dedicated SSD/HDD mounts)"), QStringLiteral("system"));
    scopeCombo_->addItem(tr("User-scoped install (no root/systemd — ~/.local/share/romycore only)"), QStringLiteral("user"));

    auto *rootRow = new QHBoxLayout;
    primaryRootEdit_ = new QLineEdit(QStringLiteral("/var/lib/romycore"), scopeBox);
    auto *browsePrimaryBtn = new QPushButton(tr("Browse…"), scopeBox);
    rootRow->addWidget(primaryRootEdit_, 1);
    rootRow->addWidget(browsePrimaryBtn);

    scopeForm->addRow(tr("Install scope:"), scopeCombo_);
    scopeForm->addRow(tr("Primary storage root:"), rootRow);
    layout->addWidget(scopeBox);

    connect(scopeCombo_, QOverload<int>::of(&QComboBox::currentIndexChanged), this, [this]() {
        const QString scope = scopeCombo_->currentData().toString();
        if (scope == QStringLiteral("user")) {
            const QString def = inspectData_.value(QStringLiteral("default_user_root")).toString(
                QDir::homePath() + QStringLiteral("/.local/share/romycore"));
            primaryRootEdit_->setText(def);
        } else {
            primaryRootEdit_->setText(inspectData_.value(QStringLiteral("default_system_root")).toString(
                QStringLiteral("/var/lib/romycore")));
        }
    });
    connect(browsePrimaryBtn, &QPushButton::clicked, this, [this]() {
        const QString dir = QFileDialog::getExistingDirectory(this, tr("Select Primary Romy Storage Folder"), primaryRootEdit_->text());
        if (!dir.isEmpty()) {
            primaryRootEdit_->setText(dir);
        }
    });

    auto *topoBox = new QGroupBox(tr("Storage Architecture"), page);
    auto *topoLayout = new QVBoxLayout(topoBox);
    topoSingleRadio_ = new QRadioButton(tr("Single SSD (Default) — everything lives cleanly under the primary storage root"), topoBox);
    topoFastRadio_ = new QRadioButton(tr("Primary + Dedicated Fast SSD Partition — models, active contexts && workspace on fast SSD"), topoBox);
    topoDeepRadio_ = new QRadioButton(tr("Primary + Deep Storage HDD Partition — long-term archival && deep retention on HDD"), topoBox);
    topoBothRadio_ = new QRadioButton(tr("Primary + Dedicated Fast SSD + Deep Storage HDD — full 3-tier persistent storage"), topoBox);
    topoSingleRadio_->setChecked(true);
    topoLayout->addWidget(topoSingleRadio_);
    topoLayout->addWidget(topoFastRadio_);
    topoLayout->addWidget(topoDeepRadio_);
    topoLayout->addWidget(topoBothRadio_);

    auto *safetyNote = new QLabel(
        tr("Safety rule: Dedicated SSD and HDD tiers require selecting a specific partition "
           "(such as /dev/nvme0n1p1 or /dev/sda3). Whole physical drives and OS/system partitions "
           "are always blocked to protect your operating system and personal data."),
        topoBox);
    safetyNote->setWordWrap(true);
    safetyNote->setStyleSheet(QStringLiteral("color: #fbbf24;"));
    topoLayout->addWidget(safetyNote);
    layout->addWidget(topoBox);

    // Fast SSD partition panel
    fastPanel_ = new QGroupBox(tr("Dedicated Fast SSD Partition (Models && Active Working Data)"), page);
    auto *fastForm = new QFormLayout(fastPanel_);
    fastPartCombo_ = new QComboBox(fastPanel_);
    fastMountEdit_ = new QLineEdit(fastPanel_);
    fastMountEdit_->setPlaceholderText(tr("e.g. /home/ai_ssd or /mnt/romy-fast-ssd"));
    auto *fastFmtRow = new QHBoxLayout;
    fastFormatCheck_ = new QCheckBox(tr("Explicitly format unformatted partition as:"), fastPanel_);
    fastFsCombo_ = new QComboBox(fastPanel_);
    fastFsCombo_->addItems({QStringLiteral("btrfs"), QStringLiteral("ext4"), QStringLiteral("xfs")});
    fastFsCombo_->setEnabled(false);
    connect(fastFormatCheck_, &QCheckBox::toggled, fastFsCombo_, &QComboBox::setEnabled);
    fastFmtRow->addWidget(fastFormatCheck_);
    fastFmtRow->addWidget(fastFsCombo_);
    fastFmtRow->addStretch(1);
    fastForm->addRow(tr("Partition (not whole disk):"), fastPartCombo_);
    fastForm->addRow(tr("Mount point:"), fastMountEdit_);
    fastForm->addRow(QString(), fastFmtRow);
    layout->addWidget(fastPanel_);

    // Deep HDD partition panel
    deepPanel_ = new QGroupBox(tr("Dedicated Deep Storage HDD Partition (Long-Term Retention && Archive)"), page);
    auto *deepForm = new QFormLayout(deepPanel_);
    deepPartCombo_ = new QComboBox(deepPanel_);
    deepMountEdit_ = new QLineEdit(deepPanel_);
    deepMountEdit_->setPlaceholderText(tr("e.g. /home/ai_hdd or /mnt/romy-deep-hdd"));
    auto *deepFmtRow = new QHBoxLayout;
    deepFormatCheck_ = new QCheckBox(tr("Explicitly format unformatted partition as:"), deepPanel_);
    deepFsCombo_ = new QComboBox(deepPanel_);
    deepFsCombo_->addItems({QStringLiteral("xfs"), QStringLiteral("ext4"), QStringLiteral("btrfs")});
    deepFsCombo_->setEnabled(false);
    connect(deepFormatCheck_, &QCheckBox::toggled, deepFsCombo_, &QComboBox::setEnabled);
    deepFmtRow->addWidget(deepFormatCheck_);
    deepFmtRow->addWidget(deepFsCombo_);
    deepFmtRow->addStretch(1);
    deepForm->addRow(tr("Partition (not whole disk):"), deepPartCombo_);
    deepForm->addRow(tr("Mount point:"), deepMountEdit_);
    deepForm->addRow(QString(), deepFmtRow);
    layout->addWidget(deepPanel_);

    // Full block device inventory table (showing blocked whole disks vs selectable partitions)
    auto *devBox = new QGroupBox(tr("Detected Block Devices && Partitions (Whole Drives Blocked)"), page);
    auto *devLayout = new QVBoxLayout(devBox);
    devicesTable_ = new QTableWidget(devBox);
    devicesTable_->setColumnCount(6);
    devicesTable_->setHorizontalHeaderLabels({
        tr("Device"), tr("Type"), tr("Class"), tr("Size"), tr("FS / Mount"), tr("Eligibility")
    });
    devicesTable_->setSelectionMode(QAbstractItemView::NoSelection);
    devicesTable_->setEditTriggers(QAbstractItemView::NoEditTriggers);
    devicesTable_->setAlternatingRowColors(true);
    devicesTable_->verticalHeader()->setVisible(false);
    devicesTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    devicesTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    devicesTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    devicesTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    devicesTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    devicesTable_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::Stretch);
    devicesTable_->setMinimumHeight(165);
    devLayout->addWidget(devicesTable_);
    layout->addWidget(devBox);

    connect(topoSingleRadio_, &QRadioButton::toggled, this, &InstallerWizardDialog::updateStorageControls);
    connect(topoFastRadio_, &QRadioButton::toggled, this, &InstallerWizardDialog::updateStorageControls);
    connect(topoDeepRadio_, &QRadioButton::toggled, this, &InstallerWizardDialog::updateStorageControls);
    connect(topoBothRadio_, &QRadioButton::toggled, this, &InstallerWizardDialog::updateStorageControls);
    connect(fastPartCombo_, QOverload<int>::of(&QComboBox::currentIndexChanged), this, &InstallerWizardDialog::updateFastPartitionDetails);
    connect(deepPartCombo_, QOverload<int>::of(&QComboBox::currentIndexChanged), this, &InstallerWizardDialog::updateDeepPartitionDetails);

    updateStorageControls();
    scroll->setWidget(page);
    return scroll;
}

QWidget *InstallerWizardDialog::buildStep3MemoryAndConf()
{
    auto *page = new QWidget(this);
    auto *layout = new QVBoxLayout(page);
    layout->setContentsMargins(0, 4, 0, 4);
    layout->setSpacing(10);

    auto *memBox = new QGroupBox(tr("Volatile Working-Memory Tier (RAM Acceleration — Zero SSD Wear)"), page);
    auto *memLayout = new QVBoxLayout(memBox);

    memTierEnabledCheck_ = new QCheckBox(
        tr("Enable volatile RAM working-memory tier (size-capped tmpfs)"), memBox);
    memTierEnabledCheck_->setChecked(true);
    memLayout->addWidget(memTierEnabledCheck_);

    auto *memForm = new QFormLayout;
    memTierSizeSpin_ = new QSpinBox(memBox);
    memTierSizeSpin_->setRange(256, 32768);
    memTierSizeSpin_->setSingleStep(512);
    memTierSizeSpin_->setSuffix(QStringLiteral(" MiB"));
    memTierSizeSpin_->setValue(4096);

    memTierMountEdit_ = new QLineEdit(QStringLiteral("/run/romycore/working-memory"), memBox);
    memForm->addRow(tr("Maximum RAM cap:"), memTierSizeSpin_);
    memForm->addRow(tr("Mount point:"), memTierMountEdit_);
    memLayout->addLayout(memForm);

    memTierHintLabel_ = new QLabel(
        tr("Deliberately volatile: active context and working sets are staged in RAM for fast retrieval "
           "without writing temporary database churn to your SSD. Persistent memory always remains safely on SSD."),
        memBox);
    memTierHintLabel_->setWordWrap(true);
    memTierHintLabel_->setStyleSheet(QStringLiteral("color: #94a3b8;"));
    memLayout->addWidget(memTierHintLabel_);

    connect(memTierEnabledCheck_, &QCheckBox::toggled, memTierSizeSpin_, &QSpinBox::setEnabled);
    connect(memTierEnabledCheck_, &QCheckBox::toggled, memTierMountEdit_, &QLineEdit::setEnabled);

    cleanupLegacyDropInCheck_ = new QCheckBox(
        tr("Remove obsolete per-machine systemd drop-in (/etc/systemd/system/romy.service.d/storage.conf)"),
        memBox);
    cleanupLegacyDropInCheck_->setVisible(false);
    memLayout->addWidget(cleanupLegacyDropInCheck_);

    resetLegacyStateCheck_ = new QCheckBox(
        tr("Start clean — archive previous legacy config/runtime history to /etc/romycore/backups/ (recommended when migrating from older setups)"),
        memBox);
    resetLegacyStateCheck_->setVisible(false);
    memLayout->addWidget(resetLegacyStateCheck_);

    autoWireCoachCheck_ = new QCheckBox(
        tr("Automatically detect this machine's hardware, start compute pipes, and set up the Romy Coach model right after install"),
        memBox);
    autoWireCoachCheck_->setChecked(true);
    memLayout->addWidget(autoWireCoachCheck_);

    layout->addWidget(memBox);

    auto *confBox = new QGroupBox(tr("Generated Linux Configuration (/etc/romycore.conf && /etc/romycore.d/*.conf)"), page);
    auto *confLayout = new QVBoxLayout(confBox);
    confPreviewEdit_ = new QPlainTextEdit(confBox);
    confPreviewEdit_->setReadOnly(true);
    confPreviewEdit_->setPlaceholderText(tr("Configuration preview will populate when validated…"));
    confLayout->addWidget(confPreviewEdit_);
    layout->addWidget(confBox, 1);

    return page;
}

QWidget *InstallerWizardDialog::buildStep4Review()
{
    auto *page = new QWidget(this);
    auto *layout = new QVBoxLayout(page);
    layout->setContentsMargins(0, 4, 0, 4);
    layout->setSpacing(10);

    validationBannerLabel_ = new QLabel(tr("Validating installation plan…"), page);
    validationBannerLabel_->setWordWrap(true);
    layout->addWidget(validationBannerLabel_);

    auto *actionsBox = new QGroupBox(tr("Planned System Installation Actions"), page);
    auto *actionsLayout = new QVBoxLayout(actionsBox);
    actionsEdit_ = new QPlainTextEdit(actionsBox);
    actionsEdit_->setReadOnly(true);
    actionsLayout->addWidget(actionsEdit_);
    layout->addWidget(actionsBox, 1);

    authorizeCheck_ = new QCheckBox(
        tr("I have reviewed the storage partitions, configuration files, and actions above, and authorize Romy Manager to install and start Romy Core."),
        page);
    connect(authorizeCheck_, &QCheckBox::toggled, this, &InstallerWizardDialog::updateStepUi);
    layout->addWidget(authorizeCheck_);

    return page;
}

QWidget *InstallerWizardDialog::buildStep5Result()
{
    auto *page = new QWidget(this);
    auto *layout = new QVBoxLayout(page);
    layout->setContentsMargins(0, 4, 0, 4);
    layout->setSpacing(10);

    resultHeadlineLabel_ = new QLabel(tr("Running installation and verification…"), page);
    resultHeadlineLabel_->setWordWrap(true);
    resultHeadlineLabel_->setStyleSheet(QStringLiteral("font-weight: 700; font-size: 14px;"));
    layout->addWidget(resultHeadlineLabel_);

    auto *verifyBox = new QGroupBox(tr("Post-Install Verification Checks"), page);
    auto *verifyLayout = new QVBoxLayout(verifyBox);
    verifyTable_ = new QTableWidget(verifyBox);
    verifyTable_->setColumnCount(3);
    verifyTable_->setHorizontalHeaderLabels({tr("Verification Check"), tr("Result"), tr("Details")});
    verifyTable_->setSelectionMode(QAbstractItemView::NoSelection);
    verifyTable_->setEditTriggers(QAbstractItemView::NoEditTriggers);
    verifyTable_->setAlternatingRowColors(true);
    verifyTable_->verticalHeader()->setVisible(false);
    verifyTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    verifyTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    verifyTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::Stretch);
    verifyLayout->addWidget(verifyTable_);
    layout->addWidget(verifyBox, 1);

    auto *logBox = new QGroupBox(tr("Installer Execution Log"), page);
    auto *logLayout = new QVBoxLayout(logBox);
    applyLogEdit_ = new QPlainTextEdit(logBox);
    applyLogEdit_->setReadOnly(true);
    applyLogEdit_->setMaximumHeight(170);
    logLayout->addWidget(applyLogEdit_);
    layout->addWidget(logBox);

    return page;
}

void InstallerWizardDialog::updateStepUi()
{
    const int idx = steps_->currentIndex();
    backButton_->setEnabled(!busy_ && idx > 0 && idx < 4);
    cancelButton_->setEnabled(!busy_);

    switch (idx) {
    case 0:
        stepHeaderLabel_->setText(tr("Step 1 of 5 — System Check && Romy Environment"));
        stepSubLabel_->setText(tr("Inspecting system identity, storage drives, RAM, configuration, and romy.service."));
        nextButton_->setText(tr("Next: Storage Architecture →"));
        nextButton_->setEnabled(!busy_ && !provisionBinary_.isEmpty());
        break;
    case 1:
        stepHeaderLabel_->setText(tr("Step 2 of 5 — Storage Architecture (Partition-Safe)"));
        stepSubLabel_->setText(tr("Use the single-SSD default or dedicate specific SSD/HDD partitions. Whole drives are always refused."));
        nextButton_->setText(tr("Next: Working Memory && Config →"));
        nextButton_->setEnabled(!busy_);
        break;
    case 2:
        stepHeaderLabel_->setText(tr("Step 3 of 5 — Volatile Working Memory && /etc/romycore.conf"));
        stepSubLabel_->setText(tr("Configure the volatile RAM acceleration tier and review the generated Linux .conf files."));
        nextButton_->setText(tr("Validate && Review Plan →"));
        nextButton_->setEnabled(!busy_);
        break;
    case 3:
        stepHeaderLabel_->setText(tr("Step 4 of 5 — Review && Authorize Installation"));
        stepSubLabel_->setText(tr("Review every action below. Privileged provisioning runs via pkexec only after your explicit approval."));
        nextButton_->setText(tr("Install && Verify Romy"));
        nextButton_->setEnabled(!busy_ && validationPassed_ && authorizeCheck_->isChecked());
        break;
    case 4:
        stepHeaderLabel_->setText(tr("Step 5 of 5 — Verification && Completion"));
        stepSubLabel_->setText(tr("Romy verifies system identity, storage directories, configuration, and Core API health before finishing."));
        nextButton_->setText(installVerified_ ? tr("Finish && Connect to Romy") : tr("Close"));
        nextButton_->setEnabled(!busy_);
        cancelButton_->setVisible(!installVerified_);
        break;
    }
}

void InstallerWizardDialog::goBack()
{
    const int idx = steps_->currentIndex();
    if (idx > 0) {
        steps_->setCurrentIndex(idx - 1);
        updateStepUi();
    }
}

void InstallerWizardDialog::goNextOrInstall()
{
    const int idx = steps_->currentIndex();
    if (idx == 0) {
        steps_->setCurrentIndex(1);
        updateStepUi();
        return;
    }
    if (idx == 1) {
        steps_->setCurrentIndex(2);
        updateStepUi();
        runValidate();
        return;
    }
    if (idx == 2) {
        steps_->setCurrentIndex(3);
        authorizeCheck_->setChecked(false);
        updateStepUi();
        runValidate();
        return;
    }
    if (idx == 3) {
        steps_->setCurrentIndex(4);
        updateStepUi();
        runApply();
        return;
    }
    if (idx == 4) {
        if (installVerified_) {
            emit installationCompleted();
            accept();
        } else {
            reject();
        }
    }
}

void InstallerWizardDialog::runInspect()
{
    if (provisionBinary_.isEmpty()) {
        statusLabel_->setText(tr("romy-provision binary was not found. Emerge/install sci-ml/romy first."));
        updateStepUi();
        return;
    }
    busy_ = true;
    statusLabel_->setText(tr("Running romy-provision inspect…"));
    updateStepUi();

    auto *proc = new QProcess(this);
    activeProc_ = proc;
    connect(proc, QOverload<int, QProcess::ExitStatus>::of(&QProcess::finished), this,
            [this, proc](int exitCode, QProcess::ExitStatus) {
        activeProc_ = nullptr;
        busy_ = false;
        const QByteArray out = proc->readAllStandardOutput();
        const QByteArray err = proc->readAllStandardError();
        proc->deleteLater();

        QJsonParseError parseErr;
        const QJsonDocument doc = QJsonDocument::fromJson(out, &parseErr);
        if (exitCode == 0 && parseErr.error == QJsonParseError::NoError && doc.isObject()) {
            populateInspectData(doc.object());
            statusLabel_->setText(tr("System inspection complete."));
        } else {
            statusLabel_->setText(tr("Inspection failed: %1").arg(QString::fromUtf8(err).trimmed()));
        }
        updateStepUi();
    });
    proc->start(provisionBinary_, {QStringLiteral("inspect"), QStringLiteral("--json")});
}

void InstallerWizardDialog::populateInspectData(const QJsonObject &report)
{
    inspectData_ = report;
    devices_ = report.value(QStringLiteral("devices")).toArray();

    struct Row { QString name; bool ok; QString detail; };
    const QJsonArray snippets = report.value(QStringLiteral("conf_snippets")).toArray();
    QStringList snippetNames;
    for (const auto &v : snippets) snippetNames.append(v.toString());

    const QList<Row> rows = {
        {tr("System User & Group"),
         report.value(QStringLiteral("user_exists")).toBool() && report.value(QStringLiteral("group_exists")).toBool(),
         report.value(QStringLiteral("user_exists")).toBool() ? tr("romycore:romycore exists") : tr("Will be created by installer")},
        {tr("/etc/romycore.conf"),
         report.value(QStringLiteral("conf_base_exists")).toBool(),
         report.value(QStringLiteral("conf_base_exists")).toBool()
             ? tr("Present (%1 snippet(s) in /etc/romycore.d/)").arg(snippetNames.size())
             : tr("Not yet created — will be generated")},
        {tr("romy.service Unit"),
         report.value(QStringLiteral("service_installed")).toBool(),
         report.value(QStringLiteral("service_active")).toBool() ? tr("Installed & active") : tr("Installed (stopped) or ready to activate")},
        {tr("Romy Core API"),
         report.value(QStringLiteral("core_healthy")).toBool(),
         report.value(QStringLiteral("core_healthy")).toBool() ? tr("Healthy & responding") : tr("Not yet running")},
    };

    statusTable_->setRowCount(rows.size());
    for (int i = 0; i < rows.size(); ++i) {
        statusTable_->setItem(i, 0, roItem(rows[i].name));
        auto *st = roItem(rows[i].ok ? tr("Ready") : tr("Pending Setup"));
        st->setForeground(rows[i].ok ? QColor(QStringLiteral("#34d399")) : QColor(QStringLiteral("#fbbf24")));
        statusTable_->setItem(i, 1, st);
        statusTable_->setItem(i, 2, roItem(rows[i].detail));
    }

    const int hostRam = report.value(QStringLiteral("host_ram_mb")).toInt();
    const int recMem = report.value(QStringLiteral("recommended_memory_tier_mb")).toInt();
    hostRamLabel_->setText(tr("Host RAM: %1 GiB  •  Recommended volatile working-memory tier: %2 MiB")
        .arg(hostRam / 1024.0, 0, 'f', 1).arg(recMem));
    if (recMem > 0) {
        memTierEnabledCheck_->setChecked(true);
        memTierSizeSpin_->setMaximum(qMax(512, hostRam / 2));
        memTierSizeSpin_->setValue(recMem);
    } else {
        memTierEnabledCheck_->setChecked(false);
    }

    const bool hasLegacy = report.value(QStringLiteral("legacy_dropin_present")).toBool();
    cleanupLegacyDropInCheck_->setVisible(hasLegacy);
    cleanupLegacyDropInCheck_->setChecked(hasLegacy);

    const bool hasLegacyCfg = report.value(QStringLiteral("legacy_config_present")).toBool();
    const bool confBaseExists = report.value(QStringLiteral("conf_base_exists")).toBool();
    resetLegacyStateCheck_->setVisible(hasLegacyCfg);
    resetLegacyStateCheck_->setChecked(hasLegacyCfg && !confBaseExists);

    const QJsonArray notes = report.value(QStringLiteral("notes")).toArray();
    if (!notes.isEmpty()) {
        QStringList list;
        for (const auto &n : notes) list.append(QStringLiteral("• ") + n.toString());
        inspectNotesLabel_->setText(list.join(QStringLiteral("\n")));
        inspectNotesLabel_->setVisible(true);
    } else {
        inspectNotesLabel_->setVisible(false);
    }

    populatePartitionCombos();
}

void InstallerWizardDialog::populatePartitionCombos()
{
    fastPartCombo_->clear();
    deepPartCombo_->clear();
    devicesTable_->setRowCount(devices_.size());

    for (int i = 0; i < devices_.size(); ++i) {
        const QJsonObject d = devices_.at(i).toObject();
        const QString path = d.value(QStringLiteral("path")).toString();
        const QString type = d.value(QStringLiteral("type")).toString();
        const QString cls = d.value(QStringLiteral("media_class")).toString().toUpper();
        const double size = d.value(QStringLiteral("size_bytes")).toDouble();
        const QString fs = d.value(QStringLiteral("fstype")).toString();
        const QString mp = d.value(QStringLiteral("mount_point")).toString();
        const QString label = d.value(QStringLiteral("label")).toString();
        const bool selectable = d.value(QStringLiteral("selectable")).toBool();
        const QString reason = d.value(QStringLiteral("reject_reason")).toString();

        QString fsMount = fs.isEmpty() ? tr("unformatted") : fs;
        if (!mp.isEmpty()) {
            fsMount += QStringLiteral(" @ ") + mp;
        }
        if (!label.isEmpty()) {
            fsMount += QStringLiteral(" [") + label + QStringLiteral("]");
        }

        auto *devItem = roItem(path);
        auto *typeItem = roItem(type);
        auto *clsItem = roItem(cls);
        auto *sizeItem = roItem(fmtBytes(size));
        auto *fsItem = roItem(fsMount);
        auto *eligItem = roItem(selectable ? tr("Selectable partition") : tr("Blocked: %1").arg(reason));

        if (!selectable) {
            const QColor dim(QStringLiteral("#64748b"));
            devItem->setForeground(dim);
            typeItem->setForeground(dim);
            clsItem->setForeground(dim);
            sizeItem->setForeground(dim);
            fsItem->setForeground(dim);
            eligItem->setForeground(QColor(QStringLiteral("#f87171")));
        } else {
            eligItem->setForeground(QColor(QStringLiteral("#34d399")));
            const QString comboText = QStringLiteral("%1 (%2, %3, %4)")
                .arg(path, cls, fmtBytes(size), fsMount);
            fastPartCombo_->addItem(comboText, d);
            deepPartCombo_->addItem(comboText, d);
        }

        devicesTable_->setItem(i, 0, devItem);
        devicesTable_->setItem(i, 1, typeItem);
        devicesTable_->setItem(i, 2, clsItem);
        devicesTable_->setItem(i, 3, sizeItem);
        devicesTable_->setItem(i, 4, fsItem);
        devicesTable_->setItem(i, 5, eligItem);
    }

    // Prefer SSD partition in fastPartCombo_ and HDD partition in deepPartCombo_.
    for (int i = 0; i < fastPartCombo_->count(); ++i) {
        const QJsonObject d = fastPartCombo_->itemData(i).toJsonObject();
        if (d.value(QStringLiteral("media_class")).toString() == QStringLiteral("ssd")) {
            fastPartCombo_->setCurrentIndex(i);
            break;
        }
    }
    for (int i = 0; i < deepPartCombo_->count(); ++i) {
        const QJsonObject d = deepPartCombo_->itemData(i).toJsonObject();
        if (d.value(QStringLiteral("media_class")).toString() == QStringLiteral("hdd")) {
            deepPartCombo_->setCurrentIndex(i);
            break;
        }
    }
    updateFastPartitionDetails();
    updateDeepPartitionDetails();
}

void InstallerWizardDialog::updateStorageControls()
{
    const bool useFast = topoFastRadio_->isChecked() || topoBothRadio_->isChecked();
    const bool useDeep = topoDeepRadio_->isChecked() || topoBothRadio_->isChecked();
    fastPanel_->setVisible(useFast);
    deepPanel_->setVisible(useDeep);
}

void InstallerWizardDialog::updateFastPartitionDetails()
{
    const QJsonObject d = fastPartCombo_->currentData().toJsonObject();
    if (d.isEmpty()) return;
    const QString mp = d.value(QStringLiteral("mount_point")).toString();
    const QString fs = d.value(QStringLiteral("fstype")).toString();
    fastMountEdit_->setText(mp.isEmpty() ? QStringLiteral("/mnt/romy-fast-ssd") : mp);
    const bool unformatted = fs.isEmpty();
    fastFormatCheck_->setVisible(unformatted);
    fastFsCombo_->setVisible(unformatted);
    fastFormatCheck_->setChecked(false);
}

void InstallerWizardDialog::updateDeepPartitionDetails()
{
    const QJsonObject d = deepPartCombo_->currentData().toJsonObject();
    if (d.isEmpty()) return;
    const QString mp = d.value(QStringLiteral("mount_point")).toString();
    const QString fs = d.value(QStringLiteral("fstype")).toString();
    deepMountEdit_->setText(mp.isEmpty() ? QStringLiteral("/mnt/romy-deep-hdd") : mp);
    const bool unformatted = fs.isEmpty();
    deepFormatCheck_->setVisible(unformatted);
    deepFsCombo_->setVisible(unformatted);
    deepFormatCheck_->setChecked(false);
}

QJsonObject InstallerWizardDialog::buildPlanJson() const
{
    QString topo = QStringLiteral("single_ssd");
    if (topoFastRadio_->isChecked()) topo = QStringLiteral("ssd_plus_fast_ssd");
    else if (topoDeepRadio_->isChecked()) topo = QStringLiteral("ssd_plus_hdd");
    else if (topoBothRadio_->isChecked()) topo = QStringLiteral("ssd_plus_fast_ssd_and_hdd");

    QJsonObject plan;
    plan.insert(QStringLiteral("scope"), scopeCombo_->currentData().toString());
    plan.insert(QStringLiteral("topology"), topo);
    plan.insert(QStringLiteral("primary_root"), primaryRootEdit_->text().trimmed());
    plan.insert(QStringLiteral("listen_addr"), QStringLiteral("127.0.0.1:8092"));
    plan.insert(QStringLiteral("cleanup_legacy_dropin"), cleanupLegacyDropInCheck_->isVisible() && cleanupLegacyDropInCheck_->isChecked());
    plan.insert(QStringLiteral("reset_legacy_state"), resetLegacyStateCheck_->isVisible() && resetLegacyStateCheck_->isChecked());

    if (topoFastRadio_->isChecked() || topoBothRadio_->isChecked()) {
        const QJsonObject d = fastPartCombo_->currentData().toJsonObject();
        QJsonObject fast;
        fast.insert(QStringLiteral("partition_device"), d.value(QStringLiteral("path")).toString());
        fast.insert(QStringLiteral("mount_point"), fastMountEdit_->text().trimmed());
        fast.insert(QStringLiteral("format_approved"), fastFormatCheck_->isVisible() && fastFormatCheck_->isChecked());
        fast.insert(QStringLiteral("filesystem"), fastFsCombo_->currentText());
        fast.insert(QStringLiteral("create_systemd_mount"), true);
        plan.insert(QStringLiteral("fast_ssd"), fast);
    }

    if (topoDeepRadio_->isChecked() || topoBothRadio_->isChecked()) {
        const QJsonObject d = deepPartCombo_->currentData().toJsonObject();
        QJsonObject deep;
        deep.insert(QStringLiteral("partition_device"), d.value(QStringLiteral("path")).toString());
        deep.insert(QStringLiteral("mount_point"), deepMountEdit_->text().trimmed());
        deep.insert(QStringLiteral("format_approved"), deepFormatCheck_->isVisible() && deepFormatCheck_->isChecked());
        deep.insert(QStringLiteral("filesystem"), deepFsCombo_->currentText());
        deep.insert(QStringLiteral("create_systemd_mount"), true);
        plan.insert(QStringLiteral("deep_hdd"), deep);
    }

    QJsonObject mem;
    mem.insert(QStringLiteral("enabled"), memTierEnabledCheck_->isChecked());
    mem.insert(QStringLiteral("backend"), QStringLiteral("tmpfs"));
    mem.insert(QStringLiteral("mount_point"), memTierMountEdit_->text().trimmed());
    mem.insert(QStringLiteral("max_size_mb"), memTierSizeSpin_->value());
    plan.insert(QStringLiteral("memory_tier"), mem);

    return plan;
}

QString InstallerWizardDialog::writePlanTempFile(const QJsonObject &plan)
{
    if (!lastPlanFilePath_.isEmpty()) {
        QFile::remove(lastPlanFilePath_);
        lastPlanFilePath_.clear();
    }
    QTemporaryFile tmp(QDir::tempPath() + QStringLiteral("/romy-install-plan-XXXXXX.json"));
    tmp.setAutoRemove(false);
    if (!tmp.open()) {
        return QString();
    }
    tmp.write(QJsonDocument(plan).toJson(QJsonDocument::Indented));
    tmp.close();
    lastPlanFilePath_ = tmp.fileName();
    return lastPlanFilePath_;
}

void InstallerWizardDialog::runValidate()
{
    const QString planPath = writePlanTempFile(buildPlanJson());
    if (planPath.isEmpty()) {
        statusLabel_->setText(tr("Failed to write temporary installation plan."));
        return;
    }

    busy_ = true;
    validationPassed_ = false;
    statusLabel_->setText(tr("Validating storage safety and generating /etc/romycore.conf preview…"));
    updateStepUi();

    auto *proc = new QProcess(this);
    activeProc_ = proc;
    connect(proc, QOverload<int, QProcess::ExitStatus>::of(&QProcess::finished), this,
            [this, proc](int, QProcess::ExitStatus) {
        activeProc_ = nullptr;
        busy_ = false;
        const QByteArray out = proc->readAllStandardOutput();
        const QByteArray err = proc->readAllStandardError();
        proc->deleteLater();

        QJsonParseError parseErr;
        const QJsonDocument doc = QJsonDocument::fromJson(out, &parseErr);
        if (parseErr.error == QJsonParseError::NoError && doc.isObject()) {
            populateValidationResult(doc.object());
        } else {
            validationBannerLabel_->setText(tr("Validation failed: %1").arg(QString::fromUtf8(err).trimmed()));
            validationBannerLabel_->setStyleSheet(QStringLiteral("color: #f87171; font-weight: 600;"));
        }
        updateStepUi();
    });
    proc->start(provisionBinary_, {QStringLiteral("validate"), QStringLiteral("--plan"), planPath, QStringLiteral("--json")});
}

void InstallerWizardDialog::populateValidationResult(const QJsonObject &report)
{
    validationData_ = report;
    validationPassed_ = report.value(QStringLiteral("valid")).toBool();

    // Populate Step 3 .conf preview.
    QStringList previewBlocks;
    const QString baseConf = report.value(QStringLiteral("generated_base_conf")).toString();
    if (!baseConf.isEmpty()) {
        previewBlocks << QStringLiteral("===== /etc/romycore.conf =====\n") + baseConf.trimmed();
    }
    const QJsonObject snippets = report.value(QStringLiteral("generated_snippets")).toObject();
    QStringList keys = snippets.keys();
    keys.sort();
    for (const QString &k : keys) {
        previewBlocks << QStringLiteral("===== /etc/romycore.d/%1 =====\n%2").arg(k, snippets.value(k).toString().trimmed());
    }
    const QJsonObject units = report.value(QStringLiteral("generated_mount_units")).toObject();
    QStringList unitKeys = units.keys();
    unitKeys.sort();
    for (const QString &u : unitKeys) {
        previewBlocks << QStringLiteral("===== /etc/systemd/system/%1 =====\n%2").arg(u, units.value(u).toString().trimmed());
    }
    if (!previewBlocks.isEmpty()) {
        confPreviewEdit_->setPlainText(previewBlocks.join(QStringLiteral("\n\n")));
    }

    // Populate Step 4 Review.
    QStringList lines;
    const QJsonArray errors = report.value(QStringLiteral("errors")).toArray();
    const QJsonArray warnings = report.value(QStringLiteral("warnings")).toArray();
    const QJsonArray actions = report.value(QStringLiteral("actions")).toArray();

    if (!errors.isEmpty()) {
        QStringList errList;
        for (const auto &e : errors) errList << QStringLiteral("• ") + e.toString();
        validationBannerLabel_->setText(tr("Blocked by safety validation:\n%1").arg(errList.join(QStringLiteral("\n"))));
        validationBannerLabel_->setStyleSheet(QStringLiteral("color: #f87171; font-weight: 600;"));
        statusLabel_->setText(tr("Fix the validation error(s) before installing."));
    } else {
        validationBannerLabel_->setText(tr("Plan validated — partition safety checks and /etc/romycore.conf syntax passed."));
        validationBannerLabel_->setStyleSheet(QStringLiteral("color: #34d399; font-weight: 600;"));
        statusLabel_->setText(tr("Validation passed. Ready to install upon authorization."));
    }

    if (!warnings.isEmpty()) {
        lines << tr("Warnings:");
        for (const auto &w : warnings) lines << QStringLiteral("  ⚠ ") + w.toString();
        lines << QString();
    }
    if (!actions.isEmpty()) {
        lines << tr("Actions that will be performed:");
        for (const auto &a : actions) lines << QStringLiteral("  ✓ ") + a.toString();
    }
    actionsEdit_->setPlainText(lines.join(QStringLiteral("\n")));
}

void InstallerWizardDialog::runApply()
{
    const QString planPath = writePlanTempFile(buildPlanJson());
    if (planPath.isEmpty()) {
        statusLabel_->setText(tr("Failed to write temporary installation plan."));
        return;
    }

    busy_ = true;
    installVerified_ = false;
    verifyTable_->setRowCount(0);
    applyLogEdit_->setPlainText(tr("Requesting administrator authorization via pkexec…"));
    resultHeadlineLabel_->setText(tr("Installing and verifying Romy Core environment…"));
    statusLabel_->setText(tr("Waiting for authorization and provisioning…"));
    updateStepUi();

    const QString pkexec = QStandardPaths::findExecutable(QStringLiteral("pkexec"));
    const QString scope = scopeCombo_->currentData().toString();

    QString program = provisionBinary_;
    QStringList args = {QStringLiteral("apply"), QStringLiteral("--plan"), planPath, QStringLiteral("--approved"), QStringLiteral("--json")};
    if (scope == QStringLiteral("system")) {
        if (pkexec.isEmpty()) {
            busy_ = false;
            resultHeadlineLabel_->setText(tr("pkexec is not available — run this command in a terminal:"));
            resultHeadlineLabel_->setStyleSheet(QStringLiteral("font-weight: 700; color: #fbbf24;"));
            applyLogEdit_->setPlainText(QStringLiteral("sudo %1 apply --plan %2 --approved").arg(provisionBinary_, planPath));
            statusLabel_->setText(tr("Run the sudo command above, then re-open Romy Manager."));
            updateStepUi();
            return;
        }
        program = pkexec;
        args.prepend(provisionBinary_);
    }

    auto *proc = new QProcess(this);
    activeProc_ = proc;
    connect(proc, QOverload<int, QProcess::ExitStatus>::of(&QProcess::finished), this,
            [this, proc](int exitCode, QProcess::ExitStatus) {
        activeProc_ = nullptr;
        busy_ = false;
        const QByteArray out = proc->readAllStandardOutput();
        const QString err = QString::fromUtf8(proc->readAllStandardError()).trimmed();
        proc->deleteLater();

        QJsonParseError parseErr;
        const QJsonDocument doc = QJsonDocument::fromJson(out, &parseErr);
        if (parseErr.error == QJsonParseError::NoError && doc.isObject()) {
            populateApplyResult(doc.object(), err, exitCode);
        } else {
            populateApplyResult(QJsonObject(), err.isEmpty() ? QString::fromUtf8(out).trimmed() : err, exitCode);
        }
        updateStepUi();
    });
    proc->start(program, args);
}

void InstallerWizardDialog::populateApplyResult(const QJsonObject &report, const QString &stderrText, int exitCode)
{
    installVerified_ = report.value(QStringLiteral("verified")).toBool();
    const bool success = report.value(QStringLiteral("success")).toBool();

    const QJsonArray verifications = report.value(QStringLiteral("verifications")).toArray();
    verifyTable_->setRowCount(verifications.size());
    for (int i = 0; i < verifications.size(); ++i) {
        const QJsonObject v = verifications.at(i).toObject();
        const bool passed = v.value(QStringLiteral("passed")).toBool();
        verifyTable_->setItem(i, 0, roItem(v.value(QStringLiteral("check")).toString()));
        auto *res = roItem(passed ? tr("PASS") : tr("FAIL"));
        res->setForeground(passed ? QColor(QStringLiteral("#34d399")) : QColor(QStringLiteral("#f87171")));
        verifyTable_->setItem(i, 1, res);
        verifyTable_->setItem(i, 2, roItem(v.value(QStringLiteral("message")).toString()));
    }

    QStringList logLines;
    const QJsonArray steps = report.value(QStringLiteral("steps")).toArray();
    for (const auto &sVal : steps) {
        const QJsonObject s = sVal.toObject();
        logLines << QStringLiteral("[%1] %2: %3")
            .arg(s.value(QStringLiteral("status")).toString().toUpper(),
                 s.value(QStringLiteral("name")).toString(),
                 s.value(QStringLiteral("message")).toString());
    }
    const QString errMsg = report.value(QStringLiteral("error")).toString();
    if (!errMsg.isEmpty()) {
        logLines << QStringLiteral("ERROR: ") + errMsg;
    }
    if (!stderrText.isEmpty()) {
        logLines << QStringLiteral("STDERR: ") + stderrText;
    }
    if (logLines.isEmpty() && exitCode != 0) {
        logLines << tr("Provisioning exited with code %1 (authorization cancelled or failed).").arg(exitCode);
    }
    applyLogEdit_->setPlainText(logLines.join(QStringLiteral("\n")));

    if (success && installVerified_) {
        if (api_ && autoWireCoachCheck_->isChecked() && scopeCombo_->currentData().toString() == QStringLiteral("system")) {
            runPostInstallCoachAutoSetup();
            return;
        }
        resultHeadlineLabel_->setText(tr("Setup complete — Romy is installed and verified!"));
        resultHeadlineLabel_->setStyleSheet(QStringLiteral("font-weight: 700; color: #34d399;"));
        statusLabel_->setText(tr("Romy Core is installed, configured, and verified."));
    } else {
        resultHeadlineLabel_->setText(tr("Installation did not complete cleanly — review checks below."));
        resultHeadlineLabel_->setStyleSheet(QStringLiteral("font-weight: 700; color: #f87171;"));
        statusLabel_->setText(tr("You can run `sudo %1 apply --plan %2 --approved` in a terminal to inspect full output.")
            .arg(provisionBinary_, lastPlanFilePath_));
    }
}

void InstallerWizardDialog::runPostInstallCoachAutoSetup()
{
    busy_ = true;
    coachAutoSetupPending_ = true;
    resultHeadlineLabel_->setText(tr("System verified — automatically wiring compute pipes and Romy Coach…"));
    resultHeadlineLabel_->setStyleSheet(QStringLiteral("font-weight: 700; color: #38bdf8;"));
    statusLabel_->setText(tr("Scanning hardware on this machine, starting compute pipes, and setting up your Coach model…"));
    updateStepUi();

    QString storageRoot = primaryRootEdit_->text().trimmed();
    if (topoFastRadio_->isChecked() || topoBothRadio_->isChecked()) {
        if (!fastMountEdit_->text().trimmed().isEmpty()) {
            storageRoot = fastMountEdit_->text().trimmed();
        }
    }
    QString archivePath;
    if (topoDeepRadio_->isChecked() || topoBothRadio_->isChecked()) {
        if (!deepMountEdit_->text().trimmed().isEmpty()) {
            archivePath = QDir::cleanPath(deepMountEdit_->text().trimmed() + QStringLiteral("/romy-archive"));
        }
    }

    QJsonObject req{
        {QStringLiteral("approved"), true},
        {QStringLiteral("storage_root"), storageRoot},
        {QStringLiteral("auto_start_pipes"), true},
        {QStringLiteral("pull_coach_model"), true},
    };
    if (!archivePath.isEmpty()) {
        req.insert(QStringLiteral("asset_archive_path"), archivePath);
    }
    api_->postJson(QStringLiteral("advisor/setup/apply"), req);
}

void InstallerWizardDialog::handleCoreResponse(const QString &endpoint, const QJsonObject &response)
{
    if (!coachAutoSetupPending_ || endpoint != QStringLiteral("advisor/setup/apply")) {
        return;
    }
    coachAutoSetupPending_ = false;
    busy_ = false;

    const QJsonObject res = response.value(QStringLiteral("result")).toObject();
    const int started = res.value(QStringLiteral("started_pipes")).toArray().size();
    const QString coachModel = res.value(QStringLiteral("coach_model")).toString();
    const QString coachStatus = res.value(QStringLiteral("coach_status")).toString();

    const int row = verifyTable_->rowCount();
    verifyTable_->insertRow(row);
    verifyTable_->setItem(row, 0, roItem(tr("auto_pipes_and_coach")));
    auto *passItem = roItem(tr("PASS"));
    passItem->setForeground(QColor(QStringLiteral("#34d399")));
    verifyTable_->setItem(row, 1, passItem);
    verifyTable_->setItem(row, 2, roItem(tr("Started %1 compute pipe(s) · Coach: %2 (%3)")
        .arg(started).arg(coachModel.isEmpty() ? tr("auto") : coachModel, coachStatus)));

    applyLogEdit_->appendPlainText(
        tr("\n[OK] coach_auto_setup: Started %1 compute pipe(s); Coach %2 (%3)")
            .arg(started).arg(coachModel, coachStatus));

    resultHeadlineLabel_->setText(tr("All done — Romy is installed, wired for your hardware, and ready to use!"));
    resultHeadlineLabel_->setStyleSheet(QStringLiteral("font-weight: 700; color: #34d399;"));
    statusLabel_->setText(tr("Click Finish to start using Romy."));
    updateStepUi();
}

void InstallerWizardDialog::handleCoreFailure(const QString &endpoint, const QString &message)
{
    if (!coachAutoSetupPending_ || endpoint != QStringLiteral("advisor/setup/apply")) {
        return;
    }
    coachAutoSetupPending_ = false;
    busy_ = false;
    applyLogEdit_->appendPlainText(tr("\n[NOTE] Automatic pipe/Coach step: %1").arg(message));
    resultHeadlineLabel_->setText(tr("System installed and verified (auto-wiring note below)."));
    resultHeadlineLabel_->setStyleSheet(QStringLiteral("font-weight: 700; color: #fbbf24;"));
    statusLabel_->setText(tr("Core is running. Click Finish to continue."));
    updateStepUi();
}
