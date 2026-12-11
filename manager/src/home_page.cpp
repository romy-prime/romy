#include "home_page.h"

#include <QAbstractItemView>
#include <QBrush>
#include <QColor>
#include <QGroupBox>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonArray>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPushButton>
#include <QScrollArea>
#include <QTableWidget>
#include <QUrl>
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

    auto *scroll = new QScrollArea(this);
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);

    auto *content = new QWidget(scroll);
    auto *layout = new QVBoxLayout(content);
    layout->setSpacing(14);

    // Hero Hardware + Coach Status Card
    auto *heroCard = new QGroupBox(tr("Your System & Coach Overview"), content);
    auto *heroLayout = new QVBoxLayout(heroCard);

    bannerTitle_ = new QLabel(tr("Scanning your compute hardware…"), heroCard);
    bannerTitle_->setObjectName(QStringLiteral("heroTitle"));
    bannerTitle_->setWordWrap(true);

    bannerSummary_ = new QLabel(
        tr("Romy inspects your actual GPUs, integrated graphics, or CPU-only memory to "
           "recommend compute pipes and starter models sized for your machine."),
        heroCard);
    bannerSummary_->setWordWrap(true);

    coachStatusLabel_ = new QLabel(tr("Coach status: checking…"), heroCard);
    coachStatusLabel_->setWordWrap(true);

    auto *heroActions = new QHBoxLayout;
    auto *refreshBtn = new QPushButton(tr("Refresh"), heroCard);
    auto *catalogBtn = new QPushButton(tr("Browse Compatible Models & Tools →"), heroCard);
    auto *pipelinesBtn = new QPushButton(tr("View Pipelines & Possibilities →"), heroCard);
    heroActions->addWidget(refreshBtn);
    heroActions->addWidget(catalogBtn);
    heroActions->addWidget(pipelinesBtn);
    heroActions->addStretch(1);

    heroLayout->addWidget(bannerTitle_);
    heroLayout->addWidget(bannerSummary_);
    heroLayout->addWidget(coachStatusLabel_);
    heroLayout->addLayout(heroActions);
    layout->addWidget(heroCard);

    // Guided Setup & Starter Coach Section
    setupGroup_ = new QGroupBox(tr("Guided Setup — Compute Pipes & Starter Coach Model"), content);
    auto *setupLayout = new QVBoxLayout(setupGroup_);

    auto *setupHint = new QLabel(
        tr("1. Review the compute pipes detected on this computer (CPU-only is supported automatically when no GPU is present).\n"
           "2. Pick a starter Coach model that fits your hardware. Models that cannot run properly on this machine are shown greyed out and cannot be selected."),
        setupGroup_);
    setupHint->setWordWrap(true);
    setupLayout->addWidget(setupHint);

    detectedPipesTable_ = new QTableWidget(setupGroup_);
    initTable(detectedPipesTable_, {
        tr("Detected Pipe"), tr("Compute"), tr("Usable Memory"), tr("Summary")
    });
    detectedPipesTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    detectedPipesTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    detectedPipesTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    detectedPipesTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::Stretch);
    detectedPipesTable_->setMaximumHeight(130);
    setupLayout->addWidget(detectedPipesTable_);

    auto *pipeActions = new QHBoxLayout;
    setupPipeButton_ = new QPushButton(tr("Set Up Recommended Compute Pipe…"), setupGroup_);
    auto *advancedBtn = new QPushButton(tr("Manage All Runtimes…"), setupGroup_);
    pipeActions->addWidget(setupPipeButton_);
    pipeActions->addWidget(advancedBtn);
    pipeActions->addStretch(1);
    setupLayout->addLayout(pipeActions);

    coachTable_ = new QTableWidget(setupGroup_);
    initTable(coachTable_, {
        tr("Starter Coach Model"), tr("Fit"), tr("Best Pipe"), tr("Safe Context"),
        tr("Status"), tr("Why It Fits / Doesn't Fit")
    });
    coachTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    coachTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    coachTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    coachTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    coachTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    coachTable_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::Stretch);
    coachTable_->setMaximumHeight(160);
    setupLayout->addWidget(coachTable_);

    auto *coachActions = new QHBoxLayout;
    installCoachButton_ = new QPushButton(tr("Install / Set Selected Model as Coach…"), setupGroup_);
    installCoachButton_->setEnabled(false);
    coachActions->addWidget(installCoachButton_);
    coachActions->addStretch(1);
    setupLayout->addLayout(coachActions);

    layout->addWidget(setupGroup_);

    // Live Managed Pipes & Workloads
    auto *liveGroup = new QGroupBox(tr("Live Compute Pipes & Current Workloads"), content);
    auto *liveLayout = new QVBoxLayout(liveGroup);
    livePipesTable_ = new QTableWidget(liveGroup);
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
    livePipesTable_->setMinimumHeight(140);
    liveLayout->addWidget(livePipesTable_);
    layout->addWidget(liveGroup);

    // Ask Coach Interactive Task Advisor
    auto *coachBox = new QGroupBox(tr("Ask Coach — Best Model & Pipe Right Now"), content);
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
    adviceTable_->setMaximumHeight(170);
    coachBoxLayout->addWidget(adviceTable_);

    layout->addWidget(coachBox);

    statusLabel_ = new QLabel(tr("Ready"), content);
    statusLabel_->setWordWrap(true);
    layout->addWidget(statusLabel_);
    layout->addStretch(1);

    scroll->setWidget(content);
    outer->addWidget(scroll);

    connect(refreshBtn, &QPushButton::clicked, this, &HomePage::refresh);
    connect(catalogBtn, &QPushButton::clicked, this, &HomePage::openCatalogRequested);
    connect(pipelinesBtn, &QPushButton::clicked, this, &HomePage::openPipelinesRequested);
    connect(advancedBtn, &QPushButton::clicked, this, &HomePage::openAdvancedRuntimeRequested);
    connect(setupPipeButton_, &QPushButton::clicked, this, &HomePage::setupRecommendedPipe);
    connect(installCoachButton_, &QPushButton::clicked, this, &HomePage::installOrAssignCoach);
    connect(askCoachButton_, &QPushButton::clicked, this, &HomePage::askCoach);
    connect(taskInput_, &QLineEdit::returnPressed, this, &HomePage::askCoach);
    connect(coachTable_, &QTableWidget::itemSelectionChanged, this, &HomePage::updateCoachButton);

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
    statusLabel_->setText(tr("Refreshing hardware profile, live compute pipes, and Coach status…"));
    api_->getJson(QStringLiteral("advisor/setup"));
}

void HomePage::handleResponse(const QString &endpoint, const QJsonObject &response)
{
    if (endpoint == QStringLiteral("advisor/setup")) {
        setupData_ = response.value(QStringLiteral("setup")).toObject();
        const QJsonObject hw = setupData_.value(QStringLiteral("hardware_profile")).toObject();
        detectedPipes_ = hw.value(QStringLiteral("detected_pipes")).toArray();
        coachOptions_ = setupData_.value(QStringLiteral("coach_options")).toArray();
        livePipes_ = setupData_.value(QStringLiteral("live_pipes")).toArray();
        populateSetup();
        populateCoachOptions();
        populateLivePipes();
        statusLabel_->setText(tr("System profile and live pipe workloads updated."));
        return;
    }

    if (endpoint == QStringLiteral("advisor/recommend")) {
        populateCoachAdvice(response.value(QStringLiteral("advice")).toObject());
        return;
    }

    if (endpoint == QStringLiteral("backends") && !pendingPipeBackendId_.isEmpty()
        && !response.contains(QStringLiteral("backends"))) {
        // Step 2 of guided pipe creation: register managed runtime.
        api_->postJson(QStringLiteral("runtime/providers"), pendingPipeRuntime_);
        return;
    }

    if (endpoint == QStringLiteral("runtime/providers") && !pendingPipeBackendId_.isEmpty()) {
        const QString id = pendingPipeBackendId_;
        pendingPipeBackendId_.clear();
        pendingPipeRuntime_ = {};
        statusLabel_->setText(tr("Starting managed compute pipe %1…").arg(id));
        api_->postJson(QStringLiteral("runtime/providers/") + QString::fromUtf8(QUrl::toPercentEncoding(id))
                           + QStringLiteral("/start"),
                       {});
        return;
    }

    if (endpoint.startsWith(QStringLiteral("runtime/providers/"))
        && endpoint.endsWith(QStringLiteral("/start"))) {
        statusLabel_->setText(tr("Compute pipe started. Refreshing overview…"));
        refresh();
        return;
    }

    if (endpoint == QStringLiteral("models/assignments/coach.advise")) {
        statusLabel_->setText(tr("Coach model assigned."));
        refresh();
        return;
    }

    if (endpoint.endsWith(QStringLiteral("/models/install"))) {
        statusLabel_->setText(tr("Coach model download queued. Once complete, select it here to assign as Coach."));
        return;
    }
}

void HomePage::handleFailure(const QString &endpoint, const QString &message)
{
    if (endpoint == QStringLiteral("advisor/setup")
        || endpoint == QStringLiteral("advisor/recommend")
        || endpoint == QStringLiteral("models/assignments/coach.advise")) {
        statusLabel_->setText(tr("Error (%1): %2").arg(endpoint, message));
    }
    if (!pendingPipeBackendId_.isEmpty()
        && (endpoint == QStringLiteral("backends") || endpoint == QStringLiteral("runtime/providers"))) {
        pendingPipeBackendId_.clear();
        pendingPipeRuntime_ = {};
        QMessageBox::warning(this, tr("Guided Pipe Setup"), message);
    }
}

void HomePage::populateSetup()
{
    const QJsonObject hw = setupData_.value(QStringLiteral("hardware_profile")).toObject();
    const QString tier = hw.value(QStringLiteral("tier_label")).toString(tr("Detected System"));
    const QString cpu = hw.value(QStringLiteral("cpu_model")).toString();
    const double ram = hw.value(QStringLiteral("system_ram_bytes")).toDouble();
    bannerTitle_->setText(tr("%1  ·  %2  ·  %3 RAM").arg(tier, cpu, fmtGiB(ram)));
    bannerSummary_->setText(hw.value(QStringLiteral("summary")).toString());

    const bool coachAssigned = setupData_.value(QStringLiteral("coach_assigned")).toBool();
    const int managedCount = setupData_.value(QStringLiteral("managed_pipes_count")).toInt();
    const int runningCount = setupData_.value(QStringLiteral("running_pipes_count")).toInt();
    if (coachAssigned) {
        coachStatusLabel_->setText(
            tr("Coach active: %1 on %2  ·  %3 of %4 Romy-managed pipe(s) running")
                .arg(setupData_.value(QStringLiteral("coach_model")).toString(),
                     setupData_.value(QStringLiteral("coach_backend_id")).toString())
                .arg(runningCount)
                .arg(managedCount));
    } else {
        coachStatusLabel_->setText(
            tr("Coach not assigned yet  ·  %1 of %2 Romy-managed pipe(s) running. "
               "Choose a recommended starter Coach model below.")
                .arg(runningCount)
                .arg(managedCount));
    }

    detectedPipesTable_->setRowCount(detectedPipes_.size());
    for (int row = 0; row < detectedPipes_.size(); ++row) {
        const QJsonObject p = detectedPipes_.at(row).toObject();
        detectedPipesTable_->setItem(row, 0, roItem(p.value(QStringLiteral("label")).toString()));
        detectedPipesTable_->setItem(row, 1, roItem(p.value(QStringLiteral("compute_class")).toString().toUpper()));
        detectedPipesTable_->setItem(row, 2, roItem(fmtGiB(p.value(QStringLiteral("usable_memory_bytes")).toDouble())));
        detectedPipesTable_->setItem(row, 3, roItem(p.value(QStringLiteral("summary")).toString()));
    }
    setupPipeButton_->setEnabled(managedCount == 0 && !detectedPipes_.isEmpty());
    if (managedCount > 0) {
        setupPipeButton_->setText(tr("Managed Compute Pipes Configured (%1)").arg(managedCount));
    } else {
        setupPipeButton_->setText(tr("Set Up Recommended Compute Pipe…"));
    }
}

void HomePage::populateCoachOptions()
{
    coachTable_->setRowCount(coachOptions_.size());
    int recommendedRow = -1;
    for (int row = 0; row < coachOptions_.size(); ++row) {
        const QJsonObject entry = coachOptions_.at(row).toObject();
        const QJsonObject item = entry.value(QStringLiteral("item")).toObject();
        const bool selectable = entry.value(QStringLiteral("selectable")).toBool();
        const bool installed = entry.value(QStringLiteral("already_installed")).toBool();
        const QString compat = entry.value(QStringLiteral("compatibility")).toString();
        const int ctx = entry.value(QStringLiteral("recommended_context")).toInt();

        QList<QTableWidgetItem *> cols = {
            roItem(item.value(QStringLiteral("name")).toString()),
            roItem(compat),
            roItem(entry.value(QStringLiteral("best_pipe_label")).toString(tr("—"))),
            roItem(ctx > 0 ? tr("%1k tokens").arg(ctx / 1024) : tr("—")),
            roItem(installed ? tr("Installed") : (selectable ? tr("Ready to download") : tr("Unavailable"))),
            roItem(entry.value(QStringLiteral("reason")).toString()),
        };
        for (int c = 0; c < cols.size(); ++c) {
            if (!selectable) {
                cols[c]->setFlags(cols[c]->flags() & ~Qt::ItemIsSelectable);
                cols[c]->setForeground(QBrush(QColor(QStringLiteral("#64748b"))));
            } else if (compat == QStringLiteral("recommended")) {
                cols[c]->setForeground(QBrush(QColor(QStringLiteral("#6ee7b7"))));
            }
            coachTable_->setItem(row, c, cols[c]);
        }
        if (compat == QStringLiteral("recommended") && selectable) {
            recommendedRow = row;
        }
    }
    if (recommendedRow >= 0) {
        coachTable_->selectRow(recommendedRow);
    }
    updateCoachButton();
}

void HomePage::populateLivePipes()
{
    livePipesTable_->setRowCount(livePipes_.size());
    for (int row = 0; row < livePipes_.size(); ++row) {
        const QJsonObject p = livePipes_.at(row).toObject();
        const bool managed = p.value(QStringLiteral("managed")).toBool();
        const QJsonArray activeModels = p.value(QStringLiteral("active_models")).toArray();
        const QJsonArray installedModels = p.value(QStringLiteral("installed_models")).toArray();
        const QJsonArray pipes = p.value(QStringLiteral("supported_pipelines")).toArray();

        QStringList activeList;
        for (const QJsonValue &v : activeModels) activeList << v.toString();
        QString workload = !managed
            ? tr("Not inspected (external)")
            : (activeList.isEmpty() ? tr("Idle") : tr("Loaded: %1").arg(activeList.join(QStringLiteral(", "))));
        const double vram = p.value(QStringLiteral("active_vram_bytes")).toDouble();
        if (managed && vram > 0) {
            workload += tr(" (%1 VRAM)").arg(fmtGiB(vram));
        }

        QStringList pipeNames;
        for (const QJsonValue &v : pipes) pipeNames << v.toString();

        QList<QTableWidgetItem *> cols = {
            roItem(p.value(QStringLiteral("display_label")).toString(p.value(QStringLiteral("name")).toString())),
            roItem(p.value(QStringLiteral("provider")).toString()),
            roItem(p.value(QStringLiteral("state")).toString()),
            roItem(workload),
            roItem(managed ? QString::number(installedModels.size()) : tr("—")),
            roItem(pipeNames.join(QStringLiteral(", "))),
        };
        for (int c = 0; c < cols.size(); ++c) {
            if (!managed) {
                cols[c]->setForeground(QBrush(QColor(QStringLiteral("#94a3b8"))));
            }
            livePipesTable_->setItem(row, c, cols[c]);
        }
    }
}

void HomePage::populateCoachAdvice(const QJsonObject &advice)
{
    const bool hasRec = advice.value(QStringLiteral("has_recommendation")).toBool();
    const QString pipeId = advice.value(QStringLiteral("detected_pipeline_id")).toString();
    const QString loadSummary = advice.value(QStringLiteral("workload_summary")).toString();
    if (hasRec) {
        adviceSummaryLabel_->setText(
            tr("Coach recommends: %1 on %2  (pipeline: %3)\nWhy: %4  ·  Live load: %5")
                .arg(advice.value(QStringLiteral("recommended_model")).toString(),
                     advice.value(QStringLiteral("recommended_label")).toString(),
                     pipeId,
                     advice.value(QStringLiteral("recommended_reason")).toString(),
                     loadSummary));
    } else {
        adviceSummaryLabel_->setText(
            tr("No ready pipe for %1: %2  (%3)")
                .arg(pipeId,
                     advice.value(QStringLiteral("recommended_reason")).toString(),
                     loadSummary));
    }

    const QJsonArray alts = advice.value(QStringLiteral("alternatives")).toArray();
    adviceTable_->setRowCount(alts.size());
    for (int row = 0; row < alts.size(); ++row) {
        const QJsonObject a = alts.at(row).toObject();
        const bool ok = a.value(QStringLiteral("selectable")).toBool();
        QList<QTableWidgetItem *> cols = {
            roItem(a.value(QStringLiteral("display_label")).toString(a.value(QStringLiteral("backend_id")).toString())),
            roItem(a.value(QStringLiteral("model")).toString(tr("—"))),
            roItem(ok ? tr("Ready") : tr("Unavailable")),
            roItem(tr("%1 active").arg(a.value(QStringLiteral("active_model_count")).toInt())),
            roItem(a.value(QStringLiteral("reason")).toString()),
        };
        for (int c = 0; c < cols.size(); ++c) {
            if (!ok) {
                cols[c]->setFlags(cols[c]->flags() & ~Qt::ItemIsSelectable);
                cols[c]->setForeground(QBrush(QColor(QStringLiteral("#64748b"))));
            }
            adviceTable_->setItem(row, c, cols[c]);
        }
    }
}

QJsonObject HomePage::selectedCoachOption() const
{
    if (!coachTable_ || coachTable_->currentRow() < 0) {
        return {};
    }
    const int idx = coachTable_->currentRow();
    return (idx >= 0 && idx < coachOptions_.size()) ? coachOptions_.at(idx).toObject() : QJsonObject{};
}

QString HomePage::preferredManagedOllamaBackendId() const
{
    QString fallback;
    for (const QJsonValue &v : livePipes_) {
        const QJsonObject p = v.toObject();
        if (!p.value(QStringLiteral("managed")).toBool() || !p.value(QStringLiteral("enabled")).toBool()) {
            continue;
        }
        if (p.value(QStringLiteral("provider")).toString() != QStringLiteral("ollama")) {
            continue;
        }
        const QString id = p.value(QStringLiteral("backend_id")).toString();
        if (p.value(QStringLiteral("state")).toString() == QStringLiteral("running")) {
            return id;
        }
        if (fallback.isEmpty()) {
            fallback = id;
        }
    }
    return fallback;
}

void HomePage::updateCoachButton()
{
    const QJsonObject opt = selectedCoachOption();
    const bool selectable = !opt.isEmpty() && opt.value(QStringLiteral("selectable")).toBool();
    const bool installed = opt.value(QStringLiteral("already_installed")).toBool();
    installCoachButton_->setEnabled(selectable && !preferredManagedOllamaBackendId().isEmpty());
    if (installed) {
        installCoachButton_->setText(tr("Assign Selected Model as Coach"));
    } else {
        installCoachButton_->setText(tr("Download Selected Starter Coach Model…"));
    }
}

void HomePage::setupRecommendedPipe()
{
    if (!api_ || detectedPipes_.isEmpty()) {
        return;
    }
    const QJsonObject primary = detectedPipes_.at(0).toObject();
    const QString computeClass = primary.value(QStringLiteral("compute_class")).toString(QStringLiteral("cpu"));
    const int port = primary.value(QStringLiteral("recommended_port")).toInt(11434);
    const QString backendId = QStringLiteral("romy-ollama-") + computeClass;
    const QString name = tr("Romy %1 Pipe (:%2)").arg(computeClass.toUpper()).arg(port);

    const auto ans = QMessageBox::question(
        this,
        tr("Set Up Recommended Compute Pipe"),
        tr("Register and start a Romy-managed %1 pipe on http://127.0.0.1:%2?\n\n"
           "Detected hardware: %3\n"
           "Romy owns and supervises this runtime cleanly inside your configured model storage.")
            .arg(computeClass.toUpper())
            .arg(port)
            .arg(primary.value(QStringLiteral("summary")).toString()),
        QMessageBox::Yes | QMessageBox::Cancel,
        QMessageBox::Cancel);
    if (ans != QMessageBox::Yes) {
        return;
    }

    QJsonObject env;
    if (computeClass == QStringLiteral("cpu")) {
        env.insert(QStringLiteral("OLLAMA_NUM_GPU"), QStringLiteral("0"));
    }
    pendingPipeBackendId_ = backendId;
    pendingPipeRuntime_ = QJsonObject{
        {QStringLiteral("backend_id"), backendId},
        {QStringLiteral("management"), QStringLiteral("managed")},
        {QStringLiteral("executable"), QStringLiteral("ollama")},
        {QStringLiteral("args"), QJsonArray{QStringLiteral("serve")}},
        {QStringLiteral("environment"), env},
        {QStringLiteral("auto_start"), true},
    };

    api_->postJson(QStringLiteral("backends"), QJsonObject{
        {QStringLiteral("id"), backendId},
        {QStringLiteral("name"), name},
        {QStringLiteral("provider"), QStringLiteral("ollama")},
        {QStringLiteral("base_url"), QStringLiteral("http://127.0.0.1:%1").arg(port)},
        {QStringLiteral("execution_target"), computeClass},
        {QStringLiteral("enabled"), true},
    });
}

void HomePage::installOrAssignCoach()
{
    if (!api_) {
        return;
    }
    const QJsonObject opt = selectedCoachOption();
    if (opt.isEmpty() || !opt.value(QStringLiteral("selectable")).toBool()) {
        return;
    }
    const QString backendId = preferredManagedOllamaBackendId();
    if (backendId.isEmpty()) {
        QMessageBox::information(this, tr("Compute Pipe Needed"),
                                 tr("Set up a Romy-managed compute pipe first."));
        return;
    }
    const QJsonObject item = opt.value(QStringLiteral("item")).toObject();
    const QString ref = item.value(QStringLiteral("install_ref")).toString();
    const bool installed = opt.value(QStringLiteral("already_installed")).toBool();

    if (installed) {
        api_->putJson(QStringLiteral("models/assignments/coach.advise"), QJsonObject{
            {QStringLiteral("backend_id"), backendId},
            {QStringLiteral("model"), ref},
        });
        return;
    }

    const auto ans = QMessageBox::question(
        this,
        tr("Download Starter Coach Model"),
        tr("Download %1 (%2) into your Romy-managed store via %3?\n\n%4")
            .arg(item.value(QStringLiteral("name")).toString(), ref, backendId,
                 opt.value(QStringLiteral("reason")).toString()),
        QMessageBox::Yes | QMessageBox::Cancel,
        QMessageBox::Cancel);
    if (ans == QMessageBox::Yes) {
        api_->postJson(QStringLiteral("backends/") + QString::fromUtf8(QUrl::toPercentEncoding(backendId))
                           + QStringLiteral("/models/install"),
                       QJsonObject{
                           {QStringLiteral("model"), ref},
                           {QStringLiteral("approved"), true},
                       });
    }
}

void HomePage::askCoach()
{
    if (!api_) {
        return;
    }
    const QString task = taskInput_->text().trimmed();
    if (task.isEmpty()) {
        return;
    }
    adviceSummaryLabel_->setText(tr("Asking Coach to evaluate live pipes and workloads…"));
    api_->postJson(QStringLiteral("advisor/recommend"), QJsonObject{
        {QStringLiteral("task"), task},
    });
}
