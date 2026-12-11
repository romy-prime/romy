#include "setup_wizard.h"

#include <QAbstractItemView>
#include <QCheckBox>
#include <QComboBox>
#include <QDir>
#include <QFileDialog>
#include <QFrame>
#include <QGroupBox>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QScrollArea>
#include <QStackedWidget>
#include <QStandardItemModel>
#include <QTableWidget>
#include <QVBoxLayout>

namespace {

QTableWidgetItem *roCell(const QString &text)
{
    auto *item = new QTableWidgetItem(text);
    item->setFlags(item->flags() & ~Qt::ItemIsEditable);
    return item;
}

QString fmtGiB(double bytes)
{
    if (bytes <= 0.0) {
        return QStringLiteral("—");
    }
    const double gib = bytes / (1024.0 * 1024.0 * 1024.0);
    if (gib < 1.0) {
        return QStringLiteral("%1 MiB").arg(bytes / (1024.0 * 1024.0), 0, 'f', 0);
    }
    return QStringLiteral("%1 GiB").arg(gib, 0, 'f', 1);
}

} // namespace

SetupWizardDialog::SetupWizardDialog(CoreApiClient *api,
                                     const QJsonObject &initialSetup,
                                     QWidget *parent)
    : QDialog(parent)
    , api_(api)
    , setupData_(initialSetup)
{
    setWindowTitle(tr("Romy Coach — Guided Setup Wizard"));
    setMinimumSize(780, 580);
    resize(860, 650);

    buildUi();
    populateFromSetup(setupData_);
    updateStepUi();

    if (api_) {
        connect(api_, &CoreApiClient::requestSucceeded, this, &SetupWizardDialog::handleResponse);
        connect(api_, &CoreApiClient::requestFailed, this, &SetupWizardDialog::handleFailure);
    }
}

void SetupWizardDialog::buildUi()
{
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(18, 16, 18, 14);
    root->setSpacing(12);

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
    steps_->addWidget(buildStep1Welcome());
    steps_->addWidget(buildStep2Storage());
    steps_->addWidget(buildStep3Capabilities());
    steps_->addWidget(buildStep4Review());
    root->addWidget(steps_, 1);

    statusLabel_ = new QLabel(tr("Ready"), this);
    statusLabel_->setWordWrap(true);
    statusLabel_->setStyleSheet(QStringLiteral("color: #94a3b8;"));
    root->addWidget(statusLabel_);

    auto *footer = new QHBoxLayout;
    cancelButton_ = new QPushButton(tr("Cancel"), this);
    recheckButton_ = new QPushButton(tr("Re-check Plan"), this);
    recheckButton_->setVisible(false);
    backButton_ = new QPushButton(tr("← Back"), this);
    nextButton_ = new QPushButton(tr("Next →"), this);
    nextButton_->setObjectName(QStringLiteral("primaryBtn"));

    footer->addWidget(cancelButton_);
    footer->addWidget(recheckButton_);
    footer->addStretch(1);
    footer->addWidget(backButton_);
    footer->addWidget(nextButton_);
    root->addLayout(footer);

    connect(cancelButton_, &QPushButton::clicked, this, &QDialog::reject);
    connect(recheckButton_, &QPushButton::clicked, this, &SetupWizardDialog::requestPreview);
    connect(backButton_, &QPushButton::clicked, this, &SetupWizardDialog::goBack);
    connect(nextButton_, &QPushButton::clicked, this, &SetupWizardDialog::goNextOrFinish);
}

QWidget *SetupWizardDialog::buildStep1Welcome()
{
    auto *page = new QWidget(this);
    auto *layout = new QVBoxLayout(page);
    layout->setContentsMargins(0, 4, 0, 4);
    layout->setSpacing(12);

    auto *hwBox = new QGroupBox(tr("Detected Hardware && Compute Pipes"), page);
    auto *hwLayout = new QVBoxLayout(hwBox);

    hwTierLabel_ = new QLabel(tr("Scanning hardware…"), hwBox);
    hwTierLabel_->setStyleSheet(QStringLiteral("font-weight: 700; color: #38bdf8;"));
    hwSummaryLabel_ = new QLabel(hwBox);
    hwSummaryLabel_->setWordWrap(true);

    pipesTable_ = new QTableWidget(hwBox);
    pipesTable_->setColumnCount(4);
    pipesTable_->setHorizontalHeaderLabels({
        tr("Compute Pipe"), tr("Tier"), tr("Usable Memory"), tr("Notes")
    });
    pipesTable_->setSelectionMode(QAbstractItemView::NoSelection);
    pipesTable_->setEditTriggers(QAbstractItemView::NoEditTriggers);
    pipesTable_->setAlternatingRowColors(true);
    pipesTable_->verticalHeader()->setVisible(false);
    pipesTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    pipesTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    pipesTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    pipesTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::Stretch);
    pipesTable_->setMaximumHeight(140);

    hwLayout->addWidget(hwTierLabel_);
    hwLayout->addWidget(hwSummaryLabel_);
    hwLayout->addWidget(pipesTable_);
    layout->addWidget(hwBox);

    auto *coachBox = new QGroupBox(tr("Automatic Romy Coach Selection"), page);
    auto *coachLayout = new QVBoxLayout(coachBox);

    autoCoachLabel_ = new QLabel(
        tr("Romy automatically chooses and wires a compact Coach model matched to your hardware. "
           "You do not have to assign it manually."),
        coachBox);
    autoCoachLabel_->setWordWrap(true);
    coachLayout->addWidget(autoCoachLabel_);

    auto *overrideRow = new QHBoxLayout;
    overrideCoachCheck_ = new QCheckBox(tr("Choose a different Coach model instead"), coachBox);
    coachOverrideCombo_ = new QComboBox(coachBox);
    coachOverrideCombo_->setEnabled(false);
    overrideRow->addWidget(overrideCoachCheck_);
    overrideRow->addWidget(coachOverrideCombo_, 1);
    coachLayout->addLayout(overrideRow);

    connect(overrideCoachCheck_, &QCheckBox::toggled, coachOverrideCombo_, &QComboBox::setEnabled);

    layout->addWidget(coachBox);
    layout->addStretch(1);
    return page;
}

QWidget *SetupWizardDialog::buildStep2Storage()
{
    auto *page = new QWidget(this);
    auto *layout = new QVBoxLayout(page);
    layout->setContentsMargins(0, 4, 0, 4);
    layout->setSpacing(12);

    auto *intro = new QLabel(
        tr("Pick one top-level folder — ideally on a dedicated fast SSD — so models, contexts, "
           "ComfyUI, runtimes, and workspace staging all live together off your OS root disk. "
           "All compute pipes share one hardened model directory underneath it."),
        page);
    intro->setWordWrap(true);
    layout->addWidget(intro);

    auto *rootBox = new QGroupBox(tr("Unified Top-Level Storage Location"), page);
    auto *rootLayout = new QVBoxLayout(rootBox);

    auto *row = new QHBoxLayout;
    storageRootEdit_ = new QLineEdit(rootBox);
    storageRootEdit_->setPlaceholderText(tr("e.g. /srv/romy or ~/.local/share/romy"));
    auto *browseBtn = new QPushButton(tr("Browse…"), rootBox);
    row->addWidget(storageRootEdit_, 1);
    row->addWidget(browseBtn);
    rootLayout->addLayout(row);

    keepExistingModelsCheck_ = new QCheckBox(rootBox);
    keepExistingModelsCheck_->setVisible(false);
    rootLayout->addWidget(keepExistingModelsCheck_);

    auto *archRow = new QHBoxLayout;
    auto *archLbl = new QLabel(tr("Optional separate archive drive (HDD):"), rootBox);
    archivePathEdit_ = new QLineEdit(rootBox);
    archivePathEdit_->setPlaceholderText(tr("Leave blank unless you want a separate deep archive folder"));
    auto *archBrowseBtn = new QPushButton(tr("Browse…"), rootBox);
    archRow->addWidget(archLbl);
    archRow->addWidget(archivePathEdit_, 1);
    archRow->addWidget(archBrowseBtn);
    rootLayout->addLayout(archRow);

    layout->addWidget(rootBox);

    auto *treeBox = new QGroupBox(tr("Unified Directory Layout Core Will Manage"), page);
    auto *treeLayout = new QVBoxLayout(treeBox);
    treePreviewEdit_ = new QPlainTextEdit(treeBox);
    treePreviewEdit_->setReadOnly(true);
    treePreviewEdit_->setMinimumHeight(165);
    treeLayout->addWidget(treePreviewEdit_);
    layout->addWidget(treeBox, 1);

    connect(storageRootEdit_, &QLineEdit::textChanged, this, &SetupWizardDialog::updateStorageTreePreview);
    connect(keepExistingModelsCheck_, &QCheckBox::toggled, this, &SetupWizardDialog::updateStorageTreePreview);
    connect(archivePathEdit_, &QLineEdit::textChanged, this, &SetupWizardDialog::updateStorageTreePreview);

    connect(browseBtn, &QPushButton::clicked, this, [this]() {
        const QString startDir = storageRootEdit_->text().trimmed().isEmpty()
            ? QDir::homePath()
            : storageRootEdit_->text().trimmed();
        const QString chosen = QFileDialog::getExistingDirectory(this, tr("Choose Unified Romy Storage Folder"), startDir);
        if (!chosen.isEmpty()) {
            storageRootEdit_->setText(chosen);
        }
    });
    connect(archBrowseBtn, &QPushButton::clicked, this, [this]() {
        const QString chosen = QFileDialog::getExistingDirectory(this, tr("Choose Optional Archive Folder"), QDir::homePath());
        if (!chosen.isEmpty()) {
            archivePathEdit_->setText(chosen);
        }
    });

    return page;
}

QWidget *SetupWizardDialog::buildStep3Capabilities()
{
    auto *page = new QWidget(this);
    auto *layout = new QVBoxLayout(page);
    layout->setContentsMargins(0, 4, 0, 4);
    layout->setSpacing(10);

    auto *intro = new QLabel(
        tr("Select what you want to do with Romy. Features that cannot run on your current hardware "
           "or installed adapters are still shown so you can see why they are unavailable."),
        page);
    intro->setWordWrap(true);
    layout->addWidget(intro);

    auto *scroll = new QScrollArea(page);
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);

    capabilitiesContainer_ = new QWidget(scroll);
    auto *capLayout = new QVBoxLayout(capabilitiesContainer_);
    capLayout->setContentsMargins(0, 0, 0, 0);
    capLayout->setSpacing(8);
    scroll->setWidget(capabilitiesContainer_);
    layout->addWidget(scroll, 1);

    discoveredNoticeLabel_ = new QLabel(page);
    discoveredNoticeLabel_->setWordWrap(true);
    discoveredNoticeLabel_->setStyleSheet(QStringLiteral("color: #fbbf24;"));
    discoveredNoticeLabel_->setVisible(false);
    layout->addWidget(discoveredNoticeLabel_);

    return page;
}

QWidget *SetupWizardDialog::buildStep4Review()
{
    auto *page = new QWidget(this);
    auto *layout = new QVBoxLayout(page);
    layout->setContentsMargins(0, 4, 0, 4);
    layout->setSpacing(10);

    auto *userBox = new QGroupBox(tr("Your Choices (easy to change later)"), page);
    auto *userLayout = new QVBoxLayout(userBox);
    userChoicesEdit_ = new QPlainTextEdit(userBox);
    userChoicesEdit_->setReadOnly(true);
    userChoicesEdit_->setMaximumHeight(115);
    userLayout->addWidget(userChoicesEdit_);
    layout->addWidget(userBox);

    auto *autoBox = new QGroupBox(tr("Handled Automatically by Romy && Coach"), page);
    auto *autoLayout = new QVBoxLayout(autoBox);
    handledAutoEdit_ = new QPlainTextEdit(autoBox);
    handledAutoEdit_->setReadOnly(true);
    handledAutoEdit_->setMinimumHeight(125);
    autoLayout->addWidget(handledAutoEdit_);
    layout->addWidget(autoBox, 1);

    auto *optsRow = new QHBoxLayout;
    autoStartPipesCheck_ = new QCheckBox(tr("Start newly configured compute pipes automatically"), page);
    autoStartPipesCheck_->setChecked(true);
    pullCoachCheck_ = new QCheckBox(tr("Download && auto-assign Coach model if not yet installed"), page);
    pullCoachCheck_->setChecked(true);
    optsRow->addWidget(autoStartPipesCheck_);
    optsRow->addWidget(pullCoachCheck_);
    optsRow->addStretch(1);
    layout->addLayout(optsRow);

    warningsLabel_ = new QLabel(page);
    warningsLabel_->setWordWrap(true);
    warningsLabel_->setStyleSheet(QStringLiteral("color: #fbbf24;"));
    warningsLabel_->setVisible(false);
    layout->addWidget(warningsLabel_);

    return page;
}

void SetupWizardDialog::populateFromSetup(const QJsonObject &setup)
{
    const QJsonObject hw = setup.value(QStringLiteral("hardware_profile")).toObject();
    hwTierLabel_->setText(hw.value(QStringLiteral("tier_label")).toString(tr("Detected System")));
    hwSummaryLabel_->setText(hw.value(QStringLiteral("summary")).toString());

    const QJsonArray pipes = hw.value(QStringLiteral("detected_pipes")).toArray();
    pipesTable_->setRowCount(pipes.size());
    for (int i = 0; i < pipes.size(); ++i) {
        const QJsonObject p = pipes.at(i).toObject();
        pipesTable_->setItem(i, 0, roCell(p.value(QStringLiteral("label")).toString()));
        pipesTable_->setItem(i, 1, roCell(p.value(QStringLiteral("compute_class")).toString().toUpper()));
        pipesTable_->setItem(i, 2, roCell(fmtGiB(p.value(QStringLiteral("usable_memory_bytes")).toDouble())));
        pipesTable_->setItem(i, 3, roCell(p.value(QStringLiteral("summary")).toString()));
    }

    // Automatic Coach summary + optional override combo (incompatible items disabled).
    const QJsonObject recCoach = setup.value(QStringLiteral("recommended_coach")).toObject();
    const QJsonObject recItem = recCoach.value(QStringLiteral("item")).toObject();
    if (!recItem.isEmpty()) {
        const QString name = recItem.value(QStringLiteral("name")).toString();
        const QString ref = recItem.value(QStringLiteral("install_ref")).toString();
        const QString reason = recCoach.value(QStringLiteral("reason")).toString();
        const bool installed = recCoach.value(QStringLiteral("already_installed")).toBool();
        autoCoachLabel_->setText(
            tr("Auto-selected Coach: %1 (%2)%3\n%4\n\n"
               "Romy will assign and wire this Coach automatically — no manual assignment needed.")
                .arg(name, ref, installed ? tr(" — already installed") : QString(), reason));
    }

    coachOverrideCombo_->clear();
    const QJsonArray coachOpts = setup.value(QStringLiteral("coach_options")).toArray();
    auto *comboModel = qobject_cast<QStandardItemModel *>(coachOverrideCombo_->model());
    for (int i = 0; i < coachOpts.size(); ++i) {
        const QJsonObject c = coachOpts.at(i).toObject();
        const QJsonObject item = c.value(QStringLiteral("item")).toObject();
        const bool selectable = c.value(QStringLiteral("selectable")).toBool();
        const QString ref = item.value(QStringLiteral("install_ref")).toString();
        QString label = QStringLiteral("%1 (%2)").arg(item.value(QStringLiteral("name")).toString(), ref);
        if (!selectable) {
            label += tr(" — unavailable: %1").arg(c.value(QStringLiteral("reason")).toString());
        }
        coachOverrideCombo_->addItem(label, ref);
        if (comboModel && !selectable) {
            if (auto *stdItem = comboModel->item(i)) {
                stdItem->setEnabled(false);
            }
        }
    }

    // Step 2 storage defaults.
    const QString rootPath = setup.value(QStringLiteral("storage_root")).toString();
    const QString existingModels = setup.value(QStringLiteral("existing_model_root")).toString();
    const bool existingModelsExists = setup.value(QStringLiteral("existing_model_root_exists")).toBool();
    storageRootEdit_->setText(rootPath);
    if (existingModelsExists && !existingModels.isEmpty()
        && existingModels != QDir(rootPath).filePath(QStringLiteral("models"))) {
        keepExistingModelsCheck_->setText(
            tr("Keep existing model store at %1 (place contexts, ComfyUI, runtimes && workspace under the new root)")
                .arg(existingModels));
        keepExistingModelsCheck_->setChecked(false);
        keepExistingModelsCheck_->setVisible(true);
    } else {
        keepExistingModelsCheck_->setChecked(false);
        keepExistingModelsCheck_->setVisible(false);
    }
    updateStorageTreePreview();

    // Step 3 capabilities.
    auto *capLayout = qobject_cast<QVBoxLayout *>(capabilitiesContainer_->layout());
    if (capLayout) {
        while (QLayoutItem *child = capLayout->takeAt(0)) {
            if (child->widget()) {
                child->widget()->deleteLater();
            }
            delete child;
        }
        capabilityChecks_.clear();

        const QJsonArray caps = setup.value(QStringLiteral("capabilities")).toArray();
        for (const QJsonValue &val : caps) {
            const QJsonObject c = val.toObject();
            const QString id = c.value(QStringLiteral("id")).toString();
            const QString title = c.value(QStringLiteral("title")).toString();
            const QString desc = c.value(QStringLiteral("description")).toString();
            const bool selectable = c.value(QStringLiteral("selectable")).toBool();
            const bool defOn = c.value(QStringLiteral("default_on")).toBool();
            const QString reason = c.value(QStringLiteral("reason")).toString();
            const QString bestName = c.value(QStringLiteral("best_fit_name")).toString();

            auto *card = new QGroupBox(capabilitiesContainer_);
            auto *cardLayout = new QVBoxLayout(card);
            cardLayout->setSpacing(4);

            QString escapedTitle = title;
            escapedTitle.replace(QLatin1Char('&'), QStringLiteral("&&"));
            auto *chk = new QCheckBox(escapedTitle, card);
            chk->setProperty("capabilityId", id);
            chk->setEnabled(selectable);
            chk->setChecked(selectable && defOn);
            if (!selectable) {
                chk->setStyleSheet(QStringLiteral("color: #64748b;"));
            }
            capabilityChecks_.append(chk);

            auto *descLbl = new QLabel(desc, card);
            descLbl->setWordWrap(true);
            descLbl->setStyleSheet(selectable ? QStringLiteral("color: #cbd5e1;") : QStringLiteral("color: #64748b;"));

            QString fitLine = selectable && !bestName.isEmpty()
                ? tr("Fits your hardware — starter pick: %1 (%2)").arg(bestName, reason)
                : tr("Unavailable on this system: %1").arg(reason);
            auto *fitLbl = new QLabel(fitLine, card);
            fitLbl->setWordWrap(true);
            fitLbl->setStyleSheet(selectable ? QStringLiteral("color: #38bdf8; font-size: 12px;")
                                             : QStringLiteral("color: #94a3b8; font-size: 12px;"));

            cardLayout->addWidget(chk);
            cardLayout->addWidget(descLbl);
            cardLayout->addWidget(fitLbl);
            capLayout->addWidget(card);
        }
        capLayout->addStretch(1);
    }

    const int discCount = setup.value(QStringLiteral("discovered_count")).toInt();
    if (discCount > 0) {
        discoveredNoticeLabel_->setText(
            tr("Note: Romy passively noticed %1 local AI service(s) outside Romy's ownership. "
               "Romy will never touch them; after setup you can optionally import models from Imports & Ownership.")
                .arg(discCount));
        discoveredNoticeLabel_->setVisible(true);
    } else {
        discoveredNoticeLabel_->setVisible(false);
    }
}

void SetupWizardDialog::updateStorageTreePreview()
{
    QString root = storageRootEdit_->text().trimmed();
    if (root.isEmpty()) {
        root = QStringLiteral("<choose a folder>");
    }
    const QString cleanRoot = QDir::cleanPath(root);
    const QString existingModels = setupData_.value(QStringLiteral("existing_model_root")).toString();
    const bool keepModels = keepExistingModelsCheck_->isVisible() && keepExistingModelsCheck_->isChecked() && !existingModels.isEmpty();
    const QString modelsRoot = keepModels ? existingModels : (cleanRoot + QStringLiteral("/models"));

    QStringList lines;
    lines << QStringLiteral("%1/").arg(cleanRoot);
    if (!keepModels) {
        lines << QStringLiteral("  ├── models/                       (unified model store — all compute pipes share one store)");
        lines << QStringLiteral("  │     ├── providers/ollama/models     (flock-locked across CUDA / iGPU / CPU)");
        lines << QStringLiteral("  │     ├── providers/llama.cpp/models  (shared GGUF weights)");
        lines << QStringLiteral("  │     └── providers/comfyui/models    (shared checkpoints & LoRAs)");
    }
    lines << QStringLiteral("  ├── contexts/                     (fast SSD context & session tier off OS disk)");
    lines << QStringLiteral("  ├── comfyui/                      (ComfyUI app, workflows & outputs)");
    lines << QStringLiteral("  ├── runtimes/                     (managed Python venvs & runtime tools)");
    lines << QStringLiteral("  └── workspace/                    (projects, render-staging, document-intake)");
    if (keepModels) {
        lines << QString();
        lines << QStringLiteral("Existing model store preserved at: %1").arg(modelsRoot);
    }
    const QString arch = archivePathEdit_->text().trimmed();
    if (!arch.isEmpty()) {
        lines << QStringLiteral("Optional archive drive: %1").arg(QDir::cleanPath(arch));
    }
    treePreviewEdit_->setPlainText(lines.join(QLatin1Char('\n')));
}

void SetupWizardDialog::updateStepUi()
{
    const int idx = steps_->currentIndex();
    backButton_->setEnabled(idx > 0 && !applying_);
    cancelButton_->setEnabled(!applying_);
    recheckButton_->setVisible(idx == 3);
    recheckButton_->setEnabled(!applying_);

    switch (idx) {
    case 0:
        stepHeaderLabel_->setText(tr("Step 1 of 4 — Meet Your Romy Coach & Hardware"));
        stepSubLabel_->setText(tr("Romy scanned your system and automatically selected the right Coach model for your hardware."));
        nextButton_->setText(tr("Next: Storage Location →"));
        nextButton_->setEnabled(true);
        break;
    case 1:
        stepHeaderLabel_->setText(tr("Step 2 of 4 — Choose One Storage Location"));
        stepSubLabel_->setText(tr("Pick one folder (e.g., on your fast SSD) so models, contexts, ComfyUI, and runtimes stay off your OS drive."));
        nextButton_->setText(tr("Next: What You Want to Do →"));
        nextButton_->setEnabled(true);
        break;
    case 2:
        stepHeaderLabel_->setText(tr("Step 3 of 4 — Choose What You Want to Do"));
        stepSubLabel_->setText(tr("Select the capabilities you care about. Everything else is handled automatically by Core and Coach."));
        nextButton_->setText(tr("Next: Review Plan →"));
        nextButton_->setEnabled(true);
        break;
    case 3:
        stepHeaderLabel_->setText(tr("Step 4 of 4 — Review & Finish"));
        stepSubLabel_->setText(tr("Here are the choices you made and everything Romy will handle automatically."));
        nextButton_->setText(applying_ ? tr("Setting Up Romy…") : tr("Finish && Set Up Romy"));
        nextButton_->setEnabled(!applying_ && previewReady_ && !hasStorageBlockers_);
        break;
    }
}

void SetupWizardDialog::goBack()
{
    const int idx = steps_->currentIndex();
    if (idx > 0) {
        steps_->setCurrentIndex(idx - 1);
        updateStepUi();
    }
}

void SetupWizardDialog::goNextOrFinish()
{
    const int idx = steps_->currentIndex();
    if (idx == 1 && storageRootEdit_->text().trimmed().isEmpty()) {
        QMessageBox::warning(this, tr("Storage Location Required"),
                             tr("Please choose a top-level folder for Romy's unified storage."));
        return;
    }
    if (idx < 3) {
        steps_->setCurrentIndex(idx + 1);
        if (steps_->currentIndex() == 3) {
            requestPreview();
        }
        updateStepUi();
        return;
    }
    applySetup();
}

QStringList SetupWizardDialog::selectedCapabilityIds() const
{
    QStringList out;
    for (QCheckBox *chk : capabilityChecks_) {
        if (chk && chk->isEnabled() && chk->isChecked()) {
            out << chk->property("capabilityId").toString();
        }
    }
    return out;
}

QString SetupWizardDialog::selectedCoachOverride() const
{
    if (!overrideCoachCheck_ || !overrideCoachCheck_->isChecked() || !coachOverrideCombo_) {
        return {};
    }
    return coachOverrideCombo_->currentData().toString().trimmed();
}

QJsonObject SetupWizardDialog::buildPreviewPayload() const
{
    QJsonObject payload;
    payload.insert(QStringLiteral("storage_root"), storageRootEdit_->text().trimmed());
    payload.insert(QStringLiteral("keep_existing_model_root"),
                   keepExistingModelsCheck_->isVisible() && keepExistingModelsCheck_->isChecked());
    payload.insert(QStringLiteral("asset_archive_path"), archivePathEdit_->text().trimmed());

    QJsonArray caps;
    for (const QString &id : selectedCapabilityIds()) {
        caps.append(id);
    }
    payload.insert(QStringLiteral("selected_capabilities"), caps);

    const QString coachOverride = selectedCoachOverride();
    if (!coachOverride.isEmpty()) {
        payload.insert(QStringLiteral("coach_model_override"), coachOverride);
    }
    return payload;
}

void SetupWizardDialog::requestPreview()
{
    if (!api_) {
        return;
    }
    previewReady_ = false;
    userChoicesEdit_->setPlainText(tr("Preparing preview…"));
    handledAutoEdit_->setPlainText(tr("Computing unified directories, compute pipes, and automatic Coach assignment…"));
    warningsLabel_->setVisible(false);
    statusLabel_->setText(tr("Asking Core to validate your setup plan (read-only)…"));
    updateStepUi();
    api_->postJson(QStringLiteral("advisor/setup/preview"), buildPreviewPayload());
}

void SetupWizardDialog::applySetup()
{
    if (!api_ || applying_) {
        return;
    }
    QJsonObject payload = buildPreviewPayload();
    payload.insert(QStringLiteral("approved"), true);
    payload.insert(QStringLiteral("auto_start_pipes"), autoStartPipesCheck_->isChecked());
    payload.insert(QStringLiteral("pull_coach_model"), pullCoachCheck_->isChecked());

    applying_ = true;
    statusLabel_->setText(tr("Applying unified storage, configuring compute pipes, and wiring your Romy Coach…"));
    updateStepUi();
    api_->postJson(QStringLiteral("advisor/setup/apply"), payload);
}

void SetupWizardDialog::handleResponse(const QString &endpoint, const QJsonObject &response)
{
    if (endpoint == QStringLiteral("advisor/setup/preview")) {
        previewData_ = response.value(QStringLiteral("preview")).toObject();
        previewReady_ = true;

        QStringList userLines;
        for (const QJsonValue &v : previewData_.value(QStringLiteral("user_choices")).toArray()) {
            userLines << QStringLiteral("• %1").arg(v.toString());
        }
        userChoicesEdit_->setPlainText(userLines.join(QLatin1Char('\n')));

        QStringList autoLines;
        for (const QJsonValue &v : previewData_.value(QStringLiteral("handled_automatically")).toArray()) {
            autoLines << QStringLiteral("✓ %1").arg(v.toString());
        }
        handledAutoEdit_->setPlainText(autoLines.join(QLatin1Char('\n')));

        QStringList blockers;
        for (const QJsonValue &v : previewData_.value(QStringLiteral("storage_blockers")).toArray()) {
            blockers << QStringLiteral("✖ %1").arg(v.toString());
        }
        hasStorageBlockers_ = !blockers.isEmpty();

        QStringList warns;
        for (const QJsonValue &v : previewData_.value(QStringLiteral("warnings")).toArray()) {
            warns << QStringLiteral("• %1").arg(v.toString());
        }
        if (hasStorageBlockers_) {
            QString combined = blockers.join(QLatin1Char('\n'));
            if (!warns.isEmpty()) {
                combined += QStringLiteral("\n") + warns.join(QLatin1Char('\n'));
            }
            warningsLabel_->setText(combined);
            warningsLabel_->setStyleSheet(QStringLiteral("color: #f87171; font-weight: 600;"));
            warningsLabel_->setVisible(true);
            statusLabel_->setText(tr("Storage permission issue detected — resolve it above and click Re-check Plan."));
        } else if (!warns.isEmpty()) {
            warningsLabel_->setText(warns.join(QLatin1Char('\n')));
            warningsLabel_->setStyleSheet(QStringLiteral("color: #fbbf24;"));
            warningsLabel_->setVisible(true);
            statusLabel_->setText(tr("Plan validated. Nothing has been changed yet — click Finish & Set Up Romy to apply."));
        } else {
            warningsLabel_->setVisible(false);
            statusLabel_->setText(tr("Plan validated. Nothing has been changed yet — click Finish & Set Up Romy to apply."));
        }
        updateStepUi();
        return;
    }

    if (endpoint == QStringLiteral("advisor/setup/apply")) {
        applying_ = false;
        const QJsonObject res = response.value(QStringLiteral("result")).toObject();
        const QJsonObject layout = res.value(QStringLiteral("storage_layout")).toObject();
        const int createdCount = res.value(QStringLiteral("created_directories")).toArray().size();
        const int pipeCount = res.value(QStringLiteral("registered_pipes")).toArray().size();
        const QString coachStatus = res.value(QStringLiteral("coach_status")).toString();
        const QString coachModel = res.value(QStringLiteral("coach_model")).toString();

        QString coachLine;
        if (coachStatus == QStringLiteral("assigned")) {
            coachLine = tr("Romy Coach (%1) is assigned and ready.").arg(coachModel);
        } else if (coachStatus == QStringLiteral("pulling_and_will_auto_assign")) {
            coachLine = tr("Downloading Romy Coach (%1) into the shared store — it will auto-assign as soon as the download completes.").arg(coachModel);
        } else {
            coachLine = tr("Romy Coach (%1) is queued and will assign once a compute pipe is started.").arg(coachModel);
        }

        QString summary = tr("Romy setup is complete!\n\n"
                             "• Unified storage root: %1\n"
                             "• Directories prepared: %2\n"
                             "• New compute pipes registered: %3\n"
                             "• %4")
                              .arg(layout.value(QStringLiteral("root")).toString())
                              .arg(createdCount)
                              .arg(pipeCount)
                              .arg(coachLine);

        const QJsonArray warns = res.value(QStringLiteral("warnings")).toArray();
        if (!warns.isEmpty()) {
            QStringList wl;
            for (const QJsonValue &w : warns) {
                wl << QStringLiteral("• %1").arg(w.toString());
            }
            summary += tr("\n\nNotes:\n%1").arg(wl.join(QLatin1Char('\n')));
        }

        QMessageBox::information(this, tr("Romy Setup Complete"), summary);
        emit setupCompleted();
        accept();
    }
}

void SetupWizardDialog::handleFailure(const QString &endpoint, const QString &message)
{
    if (endpoint == QStringLiteral("advisor/setup/preview")) {
        previewReady_ = false;
        statusLabel_->setText(tr("Preview failed: %1").arg(message));
        warningsLabel_->setText(tr("Preview error: %1").arg(message));
        warningsLabel_->setVisible(true);
        updateStepUi();
        return;
    }
    if (endpoint == QStringLiteral("advisor/setup/apply")) {
        applying_ = false;
        statusLabel_->setText(tr("Setup apply failed: %1").arg(message));
        QMessageBox::warning(this, tr("Setup Failed"), message);
        updateStepUi();
    }
}
