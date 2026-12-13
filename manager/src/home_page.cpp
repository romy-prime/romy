#include "home_page.h"
#include "setup_wizard.h"

#include <QAbstractItemView>
#include <QColor>
#include <QGridLayout>
#include <QGroupBox>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonArray>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QPushButton>
#include <QScrollArea>
#include <QSplitter>
#include <QTableWidget>
#include <QTimer>
#include <QVBoxLayout>

namespace {

QTableWidgetItem *roItem(const QString &text)
{
    auto *item = new QTableWidgetItem(text);
    item->setFlags(item->flags() & ~Qt::ItemIsEditable);
    return item;
}

void initTable(QTableWidget *table, const QStringList &headers)
{
    table->setColumnCount(headers.size());
    table->setHorizontalHeaderLabels(headers);
    table->setSelectionBehavior(QAbstractItemView::SelectRows);
    table->setSelectionMode(QAbstractItemView::SingleSelection);
    table->setAlternatingRowColors(true);
    table->verticalHeader()->setVisible(false);
    table->setEditTriggers(QAbstractItemView::NoEditTriggers);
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

HomePage::HomePage(CoreApiClient *api, QWidget *parent)
    : QWidget(parent)
    , api_(api)
{
    auto *outer = new QVBoxLayout(this);
    outer->setContentsMargins(0, 0, 0, 0);
    outer->setSpacing(6);

    auto *splitter = new QSplitter(Qt::Vertical, this);
    splitter->setChildrenCollapsible(true);
    splitter->setHandleWidth(6);

    // Top Pane: System & Coach Overview + Quick Choices (scrollable if window is small)
    auto *topScroll = new QScrollArea(splitter);
    topScroll->setWidgetResizable(true);
    topScroll->setFrameShape(QFrame::NoFrame);
    auto *content = new QWidget(topScroll);
    auto *layout = new QVBoxLayout(content);
    layout->setContentsMargins(0, 0, 0, 4);
    layout->setSpacing(10);

    // Hero Hardware + Coach Status Card
    auto *heroCard = new QGroupBox(tr("Your System && Coach Overview"), content);
    auto *heroLayout = new QVBoxLayout(heroCard);

    bannerTitle_ = new QLabel(tr("Scanning your compute hardware…"), heroCard);
    bannerTitle_->setObjectName(QStringLiteral("heroTitle"));
    bannerTitle_->setWordWrap(true);

    bannerSummary_ = new QLabel(
        tr("Romy inspects your actual GPUs, integrated graphics, or CPU-only memory and lets "
           "your Romy Coach handle compute pipes, unified storage, and model sizing automatically."),
        heroCard);
    bannerSummary_->setWordWrap(true);

    coachStatusLabel_ = new QLabel(tr("Coach status: checking…"), heroCard);
    coachStatusLabel_->setWordWrap(true);

    auto *heroActions = new QHBoxLayout;
    wizardButton_ = new QPushButton(tr("Launch Guided Setup Wizard…"), heroCard);
    wizardButton_->setObjectName(QStringLiteral("primaryBtn"));
    auto *refreshBtn = new QPushButton(tr("Refresh"), heroCard);
    auto *catalogBtn = new QPushButton(tr("Browse Compatible Models && Tools →"), heroCard);
    auto *pipelinesBtn = new QPushButton(tr("View Pipelines && Possibilities →"), heroCard);
    heroActions->addWidget(wizardButton_);
    heroActions->addWidget(refreshBtn);
    heroActions->addWidget(catalogBtn);
    heroActions->addWidget(pipelinesBtn);
    heroActions->addStretch(1);

    heroLayout->addWidget(bannerTitle_);
    heroLayout->addWidget(bannerSummary_);
    heroLayout->addWidget(coachStatusLabel_);
    heroLayout->addLayout(heroActions);
    layout->addWidget(heroCard);

    // First-run / Quick Setup Callout (shown prominently when setup is incomplete)
    wizardCard_ = new QGroupBox(tr("Guided Initial Setup — Coach Handles the Plumbing"), content);
    auto *wizardLayout = new QVBoxLayout(wizardCard_);
    wizardHintLabel_ = new QLabel(
        tr("Run the step-by-step Setup Wizard to choose one storage location (such as a dedicated SSD) "
           "for models, contexts, ComfyUI, and runtimes, pick what you want to do, and let Romy "
           "automatically wire all compute pipes and assign your Coach model."),
        wizardCard_);
    wizardHintLabel_->setWordWrap(true);
    auto *wizardCardActions = new QHBoxLayout;
    auto *startWizardBtn = new QPushButton(tr("Start Step-by-Step Setup Wizard →"), wizardCard_);
    startWizardBtn->setObjectName(QStringLiteral("primaryBtn"));
    wizardCardActions->addWidget(startWizardBtn);
    wizardCardActions->addStretch(1);
    wizardLayout->addWidget(wizardHintLabel_);
    wizardLayout->addLayout(wizardCardActions);
    wizardCard_->setVisible(false);
    layout->addWidget(wizardCard_);

    // "Things You May Want to Change or Select" — clean human-level summary
    auto *choicesCard = new QGroupBox(tr("Things You May Want to Change or Select (Everything Else Is Handled)"), content);
    auto *choicesLayout = new QVBoxLayout(choicesCard);
    choicesLayout->setSpacing(10);

    auto *grid = new QGridLayout;
    grid->setHorizontalSpacing(18);
    grid->setVerticalSpacing(8);
    grid->setColumnStretch(0, 0);
    grid->setColumnStretch(1, 1);

    auto makeValueLabel = [choicesCard]() {
        auto *lbl = new QLabel(QObject::tr("—"), choicesCard);
        lbl->setWordWrap(true);
        lbl->setAlignment(Qt::AlignLeft | Qt::AlignTop);
        lbl->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Minimum);
        lbl->setTextInteractionFlags(Qt::TextSelectableByMouse);
        return lbl;
    };
    auto addChoiceRow = [grid, choicesCard](int row, const QString &keyText, QLabel *valueLbl) {
        auto *k = new QLabel(keyText, choicesCard);
        k->setAlignment(Qt::AlignRight | Qt::AlignTop);
        k->setStyleSheet(QStringLiteral("color: #94a3b8; font-weight: 600;"));
        k->setSizePolicy(QSizePolicy::Minimum, QSizePolicy::Minimum);
        grid->addWidget(k, row, 0);
        grid->addWidget(valueLbl, row, 1);
    };

    storageRootValueLabel_ = makeValueLabel();
    sharedModelsValueLabel_ = makeValueLabel();
    contextsValueLabel_ = makeValueLabel();
    coachSummaryValueLabel_ = makeValueLabel();
    discoveredValueLabel_ = makeValueLabel();

    addChoiceRow(0, tr("Unified storage root:"), storageRootValueLabel_);
    addChoiceRow(1, tr("Shared model store (all pipes):"), sharedModelsValueLabel_);
    addChoiceRow(2, tr("Contexts & ComfyUI location:"), contextsValueLabel_);
    addChoiceRow(3, tr("Romy Coach (automatic):"), coachSummaryValueLabel_);
    addChoiceRow(4, tr("Local discovered services:"), discoveredValueLabel_);
    choicesLayout->addLayout(grid);

    auto *quickBtns = new QHBoxLayout;
    importsBtn_ = new QPushButton(tr("Imports && Ownership…"), choicesCard);
    advancedBtn_ = new QPushButton(tr("Advanced Runtimes…"), choicesCard);
    quickBtns->addWidget(importsBtn_);
    quickBtns->addWidget(advancedBtn_);
    quickBtns->addStretch(1);
    choicesLayout->addLayout(quickBtns);
    layout->addWidget(choicesCard);
    layout->addStretch(1);
    topScroll->setWidget(content);

    // Middle Pane: Live Managed Pipes & Workloads (Expert Mode)
    livePipesGroup_ = new QGroupBox(tr("Live Compute Pipes && Current Workloads"), splitter);
    auto *liveLayout = new QVBoxLayout(livePipesGroup_);
    livePipesTable_ = new QTableWidget(livePipesGroup_);
    initTable(livePipesTable_, {
        tr("Compute Pipe"), tr("Provider"), tr("State"),
        tr("Active Workload"), tr("Installed Models"), tr("Supported Pipelines")
    });
    livePipesTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::Stretch);
    livePipesTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    livePipesTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    livePipesTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    livePipesTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    livePipesTable_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::Stretch);
    liveLayout->addWidget(livePipesTable_, 1);

    // Bottom Pane: Ask Coach Interactive Task Advisor
    auto *coachBox = new QGroupBox(tr("Ask Coach — Best Model && Pipe Right Now"), splitter);
    auto *coachBoxLayout = new QVBoxLayout(coachBox);

    auto *askRow = new QHBoxLayout;
    taskInput_ = new QLineEdit(coachBox);
    taskInput_->setPlaceholderText(
        tr("Describe what you want to do (e.g. 'write a Python script', 'generate an image', 'summarize notes')…"));
    askCoachButton_ = new QPushButton(tr("Ask Coach"), coachBox);
    askRow->addWidget(taskInput_, 1);
    askRow->addWidget(askCoachButton_);
    coachBoxLayout->addLayout(askRow);

    adviceSummaryLabel_ = new QLabel(
        tr("Coach inspects your live managed pipes and current workloads to pick the best model and pipe at this moment."),
        coachBox);
    adviceSummaryLabel_->setObjectName(QStringLiteral("pageSubtitle"));
    adviceSummaryLabel_->setWordWrap(true);
    coachBoxLayout->addWidget(adviceSummaryLabel_);

    adviceTable_ = new QTableWidget(coachBox);
    initTable(adviceTable_, {
        tr("Compute Pipe"), tr("Model"), tr("Usable Now"), tr("Active Load"), tr("Coach Reason")
    });
    adviceTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    adviceTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    adviceTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    adviceTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    adviceTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::Stretch);
    coachBoxLayout->addWidget(adviceTable_, 1);

    splitter->addWidget(topScroll);
    splitter->addWidget(livePipesGroup_);
    splitter->addWidget(coachBox);
    splitter->setStretchFactor(0, 2);
    splitter->setStretchFactor(1, 2);
    splitter->setStretchFactor(2, 2);
    splitter->setSizes({310, 220, 220});
    outer->addWidget(splitter, 1);

    statusLabel_ = new QLabel(tr("Ready"), this);
    statusLabel_->setObjectName(QStringLiteral("pageSubtitle"));
    statusLabel_->setWordWrap(true);
    outer->addWidget(statusLabel_);

    connect(refreshBtn, &QPushButton::clicked, this, &HomePage::refresh);
    connect(wizardButton_, &QPushButton::clicked, this, &HomePage::launchSetupWizard);
    connect(startWizardBtn, &QPushButton::clicked, this, &HomePage::launchSetupWizard);
    connect(catalogBtn, &QPushButton::clicked, this, &HomePage::openCatalogRequested);
    connect(pipelinesBtn, &QPushButton::clicked, this, &HomePage::openPipelinesRequested);
    connect(importsBtn_, &QPushButton::clicked, this, &HomePage::openImportsRequested);
    connect(advancedBtn_, &QPushButton::clicked, this, &HomePage::openAdvancedRuntimeRequested);
    setExpertMode(false);
    connect(askCoachButton_, &QPushButton::clicked, this, &HomePage::askCoach);
    connect(taskInput_, &QLineEdit::returnPressed, this, &HomePage::askCoach);

    if (api_) {
        connect(api_, &CoreApiClient::requestSucceeded, this, &HomePage::handleResponse);
        connect(api_, &CoreApiClient::requestFailed, this, &HomePage::handleFailure);
    }
}

void HomePage::refresh()
{
    if (!api_) {
        return;
    }
    statusLabel_->setText(tr("Refreshing hardware profile, unified storage, and Coach status…"));
    api_->getJson(QStringLiteral("advisor/setup"));
}

void HomePage::setExpertMode(bool enabled)
{
    if (livePipesGroup_) {
        livePipesGroup_->setVisible(enabled);
    }
    if (importsBtn_) {
        importsBtn_->setVisible(enabled);
    }
    if (advancedBtn_) {
        advancedBtn_->setVisible(enabled);
    }
}

void HomePage::launchSetupWizard()
{
    // Route all wizard triggers to the single unified Setup Wizard owned by MainWindow.
    emit openSetupWizardRequested();
}

void HomePage::handleResponse(const QString &endpoint, const QJsonObject &response)
{
    if (endpoint == QStringLiteral("advisor/setup")) {
        setupData_ = response.value(QStringLiteral("setup")).toObject();
        livePipes_ = setupData_.value(QStringLiteral("live_pipes")).toArray();
        populateSetup();
        populateLivePipes();
        statusLabel_->setText(tr("System profile, unified storage, and live pipe workloads updated."));

        const bool needsSetup = setupData_.value(QStringLiteral("needs_setup")).toBool();
        const int managedCount = setupData_.value(QStringLiteral("managed_pipes_count")).toInt();
        // Auto-open the guided wizard only on a truly uninitialized host (0 managed pipes).
        if (needsSetup && managedCount == 0 && !autoPromptedWizard_) {
            autoPromptedWizard_ = true;
            QTimer::singleShot(150, this, &HomePage::launchSetupWizard);
        }
        return;
    }

    if (endpoint == QStringLiteral("advisor/recommend")) {
        populateCoachAdvice(response.value(QStringLiteral("advice")).toObject());
        return;
    }
}

void HomePage::handleFailure(const QString &endpoint, const QString &message)
{
    if (endpoint == QStringLiteral("advisor/setup") || endpoint == QStringLiteral("advisor/recommend")) {
        statusLabel_->setText(tr("Error (%1): %2").arg(endpoint, message));
    }
}

void HomePage::populateSetup()
{
    const QJsonObject hw = setupData_.value(QStringLiteral("hardware_profile")).toObject();
    const QString tier = hw.value(QStringLiteral("tier_label")).toString(tr("Detected System"));
    const QString cpu = hw.value(QStringLiteral("cpu_model")).toString();
    const QString summary = hw.value(QStringLiteral("summary")).toString();
    const bool cpuOnly = hw.value(QStringLiteral("cpu_only")).toBool();

    bannerTitle_->setText(QStringLiteral("%1 — %2").arg(tier, cpu));
    bannerSummary_->setText(
        cpuOnly ? summary + tr(" CPU-only mode is supported automatically — smaller models will be selected for you.")
                : summary);

    const bool coachAssigned = setupData_.value(QStringLiteral("coach_assigned")).toBool();
    const bool needsSetup = setupData_.value(QStringLiteral("needs_setup")).toBool();
    const int managedCount = setupData_.value(QStringLiteral("managed_pipes_count")).toInt();
    const int runningCount = setupData_.value(QStringLiteral("running_pipes_count")).toInt();

    const QJsonObject recCoach = setupData_.value(QStringLiteral("recommended_coach")).toObject();
    const QJsonObject recItem = recCoach.value(QStringLiteral("item")).toObject();
    const QString recName = recItem.value(QStringLiteral("name")).toString();
    const QString recRef = recItem.value(QStringLiteral("install_ref")).toString();

    if (coachAssigned) {
        const QString coachModel = setupData_.value(QStringLiteral("coach_model")).toString();
        const QString coachBackend = setupData_.value(QStringLiteral("coach_backend_id")).toString();
        coachStatusLabel_->setText(
            tr("Coach active: %1 on %2  •  Managed compute pipes: %3 (%4 running)")
                .arg(coachModel, coachBackend)
                .arg(managedCount)
                .arg(runningCount));
        coachStatusLabel_->setStyleSheet(QStringLiteral("color: #34d399; font-weight: 600;"));
        coachSummaryValueLabel_->setText(
            tr("%1 (active on %2 — managed automatically by Romy)").arg(coachModel, coachBackend));
    } else {
        coachStatusLabel_->setText(
            tr("Guided Setup ready: Coach will automatically configure %1  •  Managed pipes: %2 (%3 running)")
                .arg(recName.isEmpty() ? tr("a hardware-matched Coach model") : recName)
                .arg(managedCount)
                .arg(runningCount));
        coachStatusLabel_->setStyleSheet(QStringLiteral("color: #fbbf24; font-weight: 600;"));
        coachSummaryValueLabel_->setText(
            tr("Auto-picked: %1 (%2) — run the Setup Wizard to finish wiring automatically")
                .arg(recName.isEmpty() ? tr("auto") : recName, recRef));
    }

    wizardCard_->setVisible(needsSetup);
    wizardButton_->setText(needsSetup ? tr("Launch Guided Setup Wizard…") : tr("Re-run Setup Wizard…"));

    const QJsonObject layout = setupData_.value(QStringLiteral("storage_layout")).toObject();
    const QString rootPath = layout.value(QStringLiteral("root")).toString(
        setupData_.value(QStringLiteral("storage_root")).toString());
    const QString ollamaStore = layout.value(QStringLiteral("ollama_models")).toString();
    const QString modelsRoot = layout.value(QStringLiteral("models_root")).toString();
    const QString contextsPath = layout.value(QStringLiteral("contexts")).toString();
    const QString comfyPath = layout.value(QStringLiteral("comfyui")).toString();

    storageRootValueLabel_->setText(rootPath.isEmpty() ? tr("Not set yet (run Setup Wizard)") : rootPath);
    sharedModelsValueLabel_->setText(
        ollamaStore.isEmpty()
            ? (modelsRoot.isEmpty() ? tr("—") : modelsRoot)
            : tr("%1  (shared across all compute pipes)").arg(ollamaStore));
    contextsValueLabel_->setText(
        tr("Contexts: %1  •  ComfyUI: %2")
            .arg(contextsPath.isEmpty() ? tr("—") : contextsPath,
                 comfyPath.isEmpty() ? tr("—") : comfyPath));

    const int discCount = setupData_.value(QStringLiteral("discovered_count")).toInt();
    if (discCount > 0) {
        discoveredValueLabel_->setText(
            tr("%1 unowned local service(s) noticed (untouched — optional import available in Imports & Ownership)")
                .arg(discCount));
    } else {
        discoveredValueLabel_->setText(tr("None detected (Romy manages her own isolated resources)"));
    }
}

void HomePage::populateLivePipes()
{
    livePipesTable_->setRowCount(livePipes_.size());
    for (int i = 0; i < livePipes_.size(); ++i) {
        const QJsonObject p = livePipes_.at(i).toObject();
        const bool managed = p.value(QStringLiteral("managed")).toBool();
        const QString label = p.value(QStringLiteral("display_label")).toString(
            p.value(QStringLiteral("name")).toString());
        const QString state = p.value(QStringLiteral("state")).toString();
        const int activeCount = p.value(QStringLiteral("active_model_count")).toInt();
        const double activeVram = p.value(QStringLiteral("active_vram_bytes")).toDouble();

        QString workloadText = tr("Idle");
        if (!managed) {
            workloadText = tr("External (untouched)");
        } else if (state != QStringLiteral("running")) {
            workloadText = tr("Stopped");
        } else if (activeCount > 0) {
            QStringList activeNames;
            for (const QJsonValue &m : p.value(QStringLiteral("active_models")).toArray()) {
                activeNames << m.toString();
            }
            workloadText = tr("%1 loaded (%2)").arg(activeNames.join(QStringLiteral(", ")), fmtGiB(activeVram));
        }

        const QJsonArray installed = p.value(QStringLiteral("installed_models")).toArray();
        QStringList pipes;
        for (const QJsonValue &sp : p.value(QStringLiteral("supported_pipelines")).toArray()) {
            pipes << sp.toString();
        }

        auto *labelItem = roItem(label);
        auto *provItem = roItem(p.value(QStringLiteral("provider")).toString());
        auto *stateItem = roItem(state);
        auto *loadItem = roItem(workloadText);
        auto *instItem = roItem(managed ? QString::number(installed.size()) : QStringLiteral("—"));
        auto *pipeItem = roItem(pipes.join(QStringLiteral(", ")));

        if (!managed) {
            const QColor muted(148, 163, 184);
            for (QTableWidgetItem *it : {labelItem, provItem, stateItem, loadItem, instItem, pipeItem}) {
                it->setForeground(muted);
            }
        } else if (state == QStringLiteral("running")) {
            stateItem->setForeground(QColor(52, 211, 153));
        }

        livePipesTable_->setItem(i, 0, labelItem);
        livePipesTable_->setItem(i, 1, provItem);
        livePipesTable_->setItem(i, 2, stateItem);
        livePipesTable_->setItem(i, 3, loadItem);
        livePipesTable_->setItem(i, 4, instItem);
        livePipesTable_->setItem(i, 5, pipeItem);
    }
}

void HomePage::askCoach()
{
    if (!api_) {
        return;
    }
    const QString task = taskInput_->text().trimmed();
    if (task.isEmpty()) {
        statusLabel_->setText(tr("Enter a task description to ask Coach."));
        return;
    }
    statusLabel_->setText(tr("Asking Coach to evaluate live pipes and workloads…"));
    QJsonObject payload;
    payload.insert(QStringLiteral("task"), task);
    api_->postJson(QStringLiteral("advisor/recommend"), payload);
}

void HomePage::populateCoachAdvice(const QJsonObject &advice)
{
    const bool hasRec = advice.value(QStringLiteral("has_recommendation")).toBool();
    const QString workload = advice.value(QStringLiteral("workload_summary")).toString();
    const QString pipeId = advice.value(QStringLiteral("detected_pipeline_id")).toString();
    if (hasRec) {
        adviceSummaryLabel_->setText(
            tr("Recommended for [%1]: %2 using %3 — %4  (%5)")
                .arg(pipeId,
                     advice.value(QStringLiteral("recommended_label")).toString(),
                     advice.value(QStringLiteral("recommended_model")).toString(),
                     advice.value(QStringLiteral("recommended_reason")).toString(),
                     workload));
        adviceSummaryLabel_->setStyleSheet(QStringLiteral("color: #34d399; font-weight: 600;"));
    } else {
        adviceSummaryLabel_->setText(
            tr("No ready managed pipe for [%1]: %2  (%3)")
                .arg(pipeId, advice.value(QStringLiteral("recommended_reason")).toString(), workload));
        adviceSummaryLabel_->setStyleSheet(QStringLiteral("color: #fbbf24;"));
    }

    const QJsonArray alts = advice.value(QStringLiteral("alternatives")).toArray();
    adviceTable_->setRowCount(alts.size());
    for (int i = 0; i < alts.size(); ++i) {
        const QJsonObject a = alts.at(i).toObject();
        const bool usable = a.value(QStringLiteral("usable")).toBool();
        auto *pipeItem = roItem(a.value(QStringLiteral("display_label")).toString());
        auto *modelItem = roItem(a.value(QStringLiteral("model")).toString(QStringLiteral("—")));
        auto *usableItem = roItem(usable ? tr("Yes") : tr("No"));
        auto *loadItem = roItem(a.value(QStringLiteral("active_load")).toString());
        auto *reasonItem = roItem(a.value(QStringLiteral("reason")).toString());
        if (!usable) {
            const QColor muted(148, 163, 184);
            for (QTableWidgetItem *it : {pipeItem, modelItem, usableItem, loadItem, reasonItem}) {
                it->setForeground(muted);
            }
        } else {
            usableItem->setForeground(QColor(52, 211, 153));
        }
        adviceTable_->setItem(i, 0, pipeItem);
        adviceTable_->setItem(i, 1, modelItem);
        adviceTable_->setItem(i, 2, usableItem);
        adviceTable_->setItem(i, 3, loadItem);
        adviceTable_->setItem(i, 4, reasonItem);
    }
    statusLabel_->setText(tr("Coach recommendation updated."));
}
