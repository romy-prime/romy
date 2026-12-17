#include "home_page.h"
#include "setup_wizard.h"

#include <QAbstractItemView>
#include <QColor>
#include <QGridLayout>
#include <QFont>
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
    outer->setContentsMargins(8, 8, 8, 8);
    outer->setSpacing(16);

    auto *welcome = new QGroupBox(this);
    auto *welcomeLayout = new QVBoxLayout(welcome);
    auto *heading = new QLabel(tr("What would you like to do?"), welcome);
    heading->setObjectName(QStringLiteral("heroTitle"));
    QFont headingFont = heading->font();
    headingFont.setPointSize(20);
    headingFont.setBold(true);
    heading->setFont(headingFont);
    auto *intro = new QLabel(
        tr("Romy brings your creative tools, research, and knowledge together. "
           "Start with a task; Romy can help choose the tools and resources."),
        welcome);
    intro->setWordWrap(true);
    welcomeLayout->addWidget(heading);
    welcomeLayout->addWidget(intro);
    outer->addWidget(welcome);

    wizardCard_ = new QGroupBox(tr("Finish setting up Romy"), this);
    auto *wizardLayout = new QVBoxLayout(wizardCard_);
    wizardHintLabel_ = new QLabel(
        tr("A few setup choices are still needed before Romy is ready. "
           "The guided setup checks your system and explains each change before applying it."),
        wizardCard_);
    wizardHintLabel_->setWordWrap(true);
    wizardButton_ = new QPushButton(tr("Continue setup"), wizardCard_);
    wizardButton_->setObjectName(QStringLiteral("primaryBtn"));
    wizardLayout->addWidget(wizardHintLabel_);
    wizardLayout->addWidget(wizardButton_, 0, Qt::AlignLeft);
    wizardCard_->setVisible(false);
    outer->addWidget(wizardCard_);

    auto *actions = new QGroupBox(tr("Explore Romy"), this);
    auto *actionsLayout = new QGridLayout(actions);
    auto makeAction = [actions](const QString &title, const QString &description,
                                const QString &objectName) {
        auto *button = new QPushButton(actions);
        button->setObjectName(objectName);
        button->setMinimumHeight(76);
        auto *layout = new QVBoxLayout(button);
        auto *name = new QLabel(title, button);
        name->setStyleSheet(QStringLiteral("font-weight: 700;"));
        auto *detail = new QLabel(description, button);
        detail->setWordWrap(true);
        detail->setStyleSheet(QStringLiteral("color: #94a3b8; font-size: 11px;"));
        layout->addWidget(name);
        layout->addWidget(detail);
        return button;
    };
    auto *createButton = makeAction(
        tr("Create something"), tr("Run a creative or technical workflow."), QStringLiteral("primaryBtn"));
    auto *discoverButton = makeAction(
        tr("Find models & tools"), tr("Browse available models and connected capabilities."), QString());
    auto *knowledgeButton = makeAction(
        tr("Open knowledge"), tr("Search and work with your saved knowledge."), QString());
    actionsLayout->addWidget(createButton, 0, 0);
    actionsLayout->addWidget(discoverButton, 0, 1);
    actionsLayout->addWidget(knowledgeButton, 1, 0, 1, 2);
    outer->addWidget(actions);

    auto *coach = new QGroupBox(tr("Ask Romy"), this);
    auto *coachLayout = new QVBoxLayout(coach);
    auto *coachIntro = new QLabel(
        tr("Describe what you want to accomplish. Romy will check the available tools and recommend a way forward."),
        coach);
    coachIntro->setWordWrap(true);
    auto *askRow = new QHBoxLayout;
    taskInput_ = new QLineEdit(coach);
    taskInput_->setPlaceholderText(tr("For example: research a topic, create an image, or write a script…"));
    askCoachButton_ = new QPushButton(tr("Ask Romy"), coach);
    askCoachButton_->setObjectName(QStringLiteral("primaryBtn"));
    askRow->addWidget(taskInput_, 1);
    askRow->addWidget(askCoachButton_);
    adviceSummaryLabel_ = new QLabel(tr("Ready when you are."), coach);
    adviceSummaryLabel_->setWordWrap(true);
    adviceTable_ = new QTableWidget(coach);
    initTable(adviceTable_, {tr("Compute Pipe"), tr("Model"), tr("Usable Now"),
                             tr("Active Load"), tr("Reason")});
    adviceTable_->setVisible(false);
    coachLayout->addWidget(coachIntro);
    coachLayout->addLayout(askRow);
    coachLayout->addWidget(adviceSummaryLabel_);
    coachLayout->addWidget(adviceTable_);
    outer->addWidget(coach);

    statusLabel_ = new QLabel(tr("Connecting to Romy…"), this);
    statusLabel_->setObjectName(QStringLiteral("pageSubtitle"));
    statusLabel_->setWordWrap(true);
    outer->addWidget(statusLabel_);
    outer->addStretch(1);

    // Detailed machine diagnostics remain available in Expert Mode, not on the
    // everyday landing page. Keep their data widgets alive for existing API
    // response handling without making them part of the normal workflow.
    auto *diagnostics = new QWidget(this);
    diagnostics->hide();
    bannerTitle_ = new QLabel(diagnostics);
    bannerSummary_ = new QLabel(diagnostics);
    coachStatusLabel_ = new QLabel(diagnostics);
    storageRootValueLabel_ = new QLabel(diagnostics);
    sharedModelsValueLabel_ = new QLabel(diagnostics);
    contextsValueLabel_ = new QLabel(diagnostics);
    coachSummaryValueLabel_ = new QLabel(diagnostics);
    discoveredValueLabel_ = new QLabel(diagnostics);
    livePipesGroup_ = new QGroupBox(diagnostics);
    livePipesTable_ = new QTableWidget(livePipesGroup_);
    initTable(livePipesTable_, {tr("Compute Pipe"), tr("Provider"), tr("State"),
                                tr("Active Workload"), tr("Installed Models"),
                                tr("Supported Pipelines")});
    importsBtn_ = new QPushButton(diagnostics);
    advancedBtn_ = new QPushButton(diagnostics);

    connect(wizardButton_, &QPushButton::clicked, this, &HomePage::launchSetupWizard);
    connect(createButton, &QPushButton::clicked, this, &HomePage::openPipelinesRequested);
    connect(discoverButton, &QPushButton::clicked, this, &HomePage::openCatalogRequested);
    connect(knowledgeButton, &QPushButton::clicked, this, [this]() {
        // Knowledge is the third primary work area in the Manager.
        emit openKnowledgeRequested();
    });
    connect(askCoachButton_, &QPushButton::clicked, this, &HomePage::askCoach);
    connect(taskInput_, &QLineEdit::returnPressed, this, &HomePage::askCoach);

    agentPollTimer_ = new QTimer(this);
    agentPollTimer_->setInterval(1500);
    connect(agentPollTimer_, &QTimer::timeout, this, [this]() {
        if (api_ && !activeAgentJobId_.isEmpty()) {
            api_->getJson(QStringLiteral("jobs/") + activeAgentJobId_);
        } else {
            agentPollTimer_->stop();
        }
    });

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

        // Setup is offered as a clear Home action, never launched over the user's
        // current work without consent.
        return;
    }

    if (endpoint == QStringLiteral("agent/run")) {
        const QJsonObject job = response.value(QStringLiteral("job")).toObject();
        activeAgentJobId_ = job.value(QStringLiteral("id")).toString();
        if (activeAgentJobId_.isEmpty()) {
            askCoachButton_->setEnabled(true);
            statusLabel_->setText(tr("Romy accepted the request but Core did not return a job ID."));
            return;
        }
        adviceSummaryLabel_->setText(
            tr("Romy is working — %1").arg(job.value(QStringLiteral("message")).toString(
                tr("Think / Know / Act / Verify / Learn"))));
        statusLabel_->setText(tr("Agent job %1 is running.").arg(activeAgentJobId_));
        agentPollTimer_->start();
        api_->getJson(QStringLiteral("jobs/") + activeAgentJobId_);
        return;
    }

    if (endpoint.startsWith(QStringLiteral("jobs/"))
        && endpoint.mid(QStringLiteral("jobs/").size()) == activeAgentJobId_) {
        const QJsonObject job = response.value(QStringLiteral("job")).toObject();
        const QString state = job.value(QStringLiteral("status")).toString();
        const QString message = job.value(QStringLiteral("message")).toString();
        adviceSummaryLabel_->setText(
            tr("Romy — %1%2").arg(state, message.isEmpty() ? QString() : QStringLiteral(": ") + message));

        if (state == QStringLiteral("queued") || state == QStringLiteral("running")
            || state == QStringLiteral("cancelling")) {
            return;
        }

        agentPollTimer_->stop();
        askCoachButton_->setEnabled(true);
        activeAgentJobId_.clear();
        const QJsonObject result = job.value(QStringLiteral("result")).toObject();
        QStringList sections;
        const QString output = result.value(QStringLiteral("output")).toString();
        if (!output.isEmpty()) {
            sections << output;
        }
        const QJsonArray warnings = result.value(QStringLiteral("warnings")).toArray();
        if (!warnings.isEmpty()) {
            QStringList warningLines;
            for (const QJsonValue &warning : warnings) {
                warningLines << QStringLiteral("• ") + warning.toString();
            }
            sections << tr("Warnings:\n%1").arg(warningLines.join(QStringLiteral("\n")));
        }
        if (sections.isEmpty()) {
            const QString error = job.value(QStringLiteral("error")).toString();
            sections << (error.isEmpty() ? message : error);
        }
        adviceSummaryLabel_->setText(sections.join(QStringLiteral("\n\n")));
        adviceSummaryLabel_->setTextInteractionFlags(Qt::TextSelectableByMouse);
        statusLabel_->setText(
            state == QStringLiteral("succeeded")
                ? tr("Romy finished the task.")
                : tr("Romy stopped without verified completion (%1).").arg(state));
        taskInput_->clear();
        return;
    }
}

void HomePage::handleFailure(const QString &endpoint, const QString &message)
{
    if (endpoint == QStringLiteral("advisor/setup")) {
        statusLabel_->setText(tr("Error (%1): %2").arg(endpoint, message));
        return;
    }
    if (endpoint == QStringLiteral("agent/run")) {
        askCoachButton_->setEnabled(true);
        statusLabel_->setText(tr("Romy could not start the task: %1").arg(message));
        return;
    }
    if (endpoint.startsWith(QStringLiteral("jobs/"))
        && endpoint.mid(QStringLiteral("jobs/").size()) == activeAgentJobId_) {
        statusLabel_->setText(tr("Could not refresh agent status: %1").arg(message));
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
    if (!activeAgentJobId_.isEmpty()) {
        statusLabel_->setText(tr("Romy is already working on a task."));
        return;
    }
    askCoachButton_->setEnabled(false);
    adviceTable_->setVisible(false);
    adviceSummaryLabel_->setText(tr("Romy is starting Think / Know / Act / Verify / Learn…"));
    statusLabel_->setText(tr("Submitting task to Romy's agent…"));
    QJsonObject payload;
    payload.insert(QStringLiteral("goal"), task);
    api_->postJson(QStringLiteral("agent/run"), payload);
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
