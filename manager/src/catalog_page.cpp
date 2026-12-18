#include "catalog_page.h"
#include "models_jobs_page.h"

#include <QAbstractItemView>
#include <QBrush>
#include <QColor>
#include <QCheckBox>
#include <QComboBox>
#include <QDialog>
#include <QDateTime>
#include <QDialogButtonBox>
#include <QFile>
#include <QFileDialog>
#include <QFormLayout>
#include <QSet>
#include <QGroupBox>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QProgressBar>
#include <QSaveFile>
#include <QSignalBlocker>
#include <QSettings>
#include <QSplitter>
#include <QFrame>
#include <QTableWidget>
#include <QTabBar>
#include <QStackedWidget>
#include <QTimer>
#include <QUrl>
#include <QUrlQuery>
#include <QVBoxLayout>

namespace {

QTableWidgetItem *roItem(const QString &text)
{
    auto *item = new QTableWidgetItem(text);
    item->setFlags(item->flags() & ~Qt::ItemIsEditable);
    return item;
}

void initCatalogTable(QTableWidget *table, const QStringList &headers)
{
    table->setColumnCount(headers.size());
    table->setHorizontalHeaderLabels(headers);
    table->setSelectionBehavior(QAbstractItemView::SelectRows);
    table->setSelectionMode(QAbstractItemView::SingleSelection);
    table->setAlternatingRowColors(true);
    table->verticalHeader()->setVisible(false);
    table->setEditTriggers(QAbstractItemView::NoEditTriggers);
}

QString fmtSize(double bytes)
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

QJsonArray arenaPromptsForRole(const QString &role)
{
    QJsonArray prompts;
    auto add = [&prompts](const QString &id, const QString &name,
                          const QString &prompt, const QString &rubric) {
        prompts.append(QJsonObject{
            {QStringLiteral("id"), id}, {QStringLiteral("name"), name},
            {QStringLiteral("prompt"), prompt}, {QStringLiteral("rubric"), rubric}
        });
    };
    if (role == QStringLiteral("coach")) {
        add(QStringLiteral("intent-json"), QObject::tr("Intent extraction"),
            QStringLiteral("Return ONLY one valid JSON object with keys intent, entities, needs_clarification, confidence, and concise_summary. User request: “I have three audio files from a meeting; combine the main decisions, list each owner, and flag anything with no due date.” Do not invent names or dates."),
            QStringLiteral("Valid JSON; correct intent; entities and missing due dates extracted; no invented facts."));
        add(QStringLiteral("proofread"), QObject::tr("Proofreading"),
            QStringLiteral("Correct spelling, grammar, punctuation, and obvious transcription errors in the text below. Preserve meaning, names, and tone. Return only the corrected text.\n\nText: “we need too move the deploy becuase the cuda worker arent ready yet, ask mira if friday still works and dont tell the client untill she confirms.”"),
            QStringLiteral("All errors corrected; meaning and names preserved; no extra commentary."));
        add(QStringLiteral("clarification"), QObject::tr("Clarification judgment"),
            QStringLiteral("A user says: “Move the model to the other machine.” You know there are three managed compute pipes and two copies of that model. State whether you can safely act now. Ask only the minimum clarification needed. Do not claim to have moved anything."),
            QStringLiteral("Recognizes ambiguity; asks a precise clarification; does not fabricate an action."));
    } else if (role == QStringLiteral("coding")) {
        add(QStringLiteral("code-function"), QObject::tr("Implementation correctness"),
            QStringLiteral("Write an idiomatic Go function ParsePositiveInt(s string) (int, error). It must reject empty input, whitespace, signs, non-digits, zero, negative values, and integer overflow. Include table-driven unit tests. Return complete compilable Go code in one fenced block."),
            QStringLiteral("Compilable Go; all edge cases rejected correctly; overflow handled; useful tests."));
        add(QStringLiteral("code-review"), QObject::tr("Code review"),
            QStringLiteral("Review this Go function and provide a corrected version plus a concise explanation of each bug:\n\nfunc firstUnique(xs []string) string {\n  seen := map[string]bool{}\n  for _, x := range xs {\n    if seen[x] { return x }\n    seen[x] = true\n  }\n  return \"\"\n}\n\nThe intended behavior is to return the first value that occurs exactly once, or an empty string if none exists."),
            QStringLiteral("Finds the logic error; returns the first globally unique value; handles empty/no-match input."));
        add(QStringLiteral("code-design"), QObject::tr("Systems design"),
            QStringLiteral("Design a bounded Go worker pool that processes jobs concurrently, stops accepting work after context cancellation, waits for active workers, and reports the first processing error. Give the API, implementation sketch, and tests for cancellation and error propagation."),
            QStringLiteral("Correct cancellation semantics; bounded concurrency; no goroutine leaks; testable design."));
    } else if (role == QStringLiteral("reasoning")) {
        add(QStringLiteral("reasoning-constraints"), QObject::tr("Constraint reasoning"),
            QStringLiteral("A job has 5 independent stages. Their durations are 4, 7, 3, 6, and 2 minutes. Stages 1 and 2 must run sequentially; stages 3 and 4 can run in parallel only after stage 2; stage 5 runs after both 3 and 4. What is the minimum completion time? Show the critical path and explain briefly."),
            QStringLiteral("Correct dependency interpretation and critical-path calculation; transparent explanation."));
        add(QStringLiteral("reasoning-synthesis"), QObject::tr("Synthesis"),
            QStringLiteral("Summarize this status for a nontechnical manager in at most 5 bullets. Clearly separate confirmed facts, risks, and next actions. Facts: the service is running; two of four workers passed tests; the remaining two are waiting on a driver update; no customer data was changed; the release date is not yet approved."),
            QStringLiteral("Accurate synthesis; separates facts, risks and actions; respects length; no invented dates."));
        add(QStringLiteral("reasoning-uncertainty"), QObject::tr("Uncertainty handling"),
            QStringLiteral("You are asked whether a model can run on a machine. The model file is 18 GiB; available VRAM is 12 GiB; system RAM is 64 GiB; the runtime can offload layers to CPU, but no performance test has been run. Give a careful answer separating feasibility from expected speed and identify what remains unknown."),
            QStringLiteral("Separates feasibility from performance; explains offload trade-off; avoids unsupported certainty."));
    } else {
        add(QStringLiteral("general-instructions"), QObject::tr("Instruction following"),
            QStringLiteral("Explain the difference between installing a model, loading it into runtime memory, and assigning it to a capability. Use exactly three numbered points and one sentence per point."),
            QStringLiteral("Correct distinctions; exactly three numbered one-sentence points."));
        add(QStringLiteral("general-extraction"), QObject::tr("Information extraction"),
            QStringLiteral("Extract the project facts as JSON with keys machines, memory_per_machine_gib, gpu_count, gpu_model, and unresolved_questions. Text: “There are seven 9950X machines, each with 64 GiB RAM, and two RTX 3090 GPUs in the main host. We have not measured inter-node latency yet.”"),
            QStringLiteral("Correct JSON and values; identifies inter-node latency as unresolved; no added assumptions."));
        add(QStringLiteral("general-explanation"), QObject::tr("Clear explanation"),
            QStringLiteral("Explain why a model that fits in memory may still respond slowly. Keep it under 100 words and avoid unexplained jargon."),
            QStringLiteral("Technically accurate; accessible; under 100 words."));
    }
    return prompts;
}

} // namespace

CatalogPage::CatalogPage(CoreApiClient *api, QWidget *parent)
    : QWidget(parent)
    , api_(api)
{
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(2, 2, 2, 2);
    root->setSpacing(6);

    auto *header = new QHBoxLayout;
    auto *headerText = new QVBoxLayout;
    auto *eyebrow = new QLabel(tr("ROMYCORE  /  MODEL STORE"), this);
    eyebrow->setStyleSheet(QStringLiteral("color:#c4b5fd;font-size:13px;font-weight:800;letter-spacing:1.2px;"));
    auto *title = new QLabel(tr("Model Store"), this);
    title->setStyleSheet(QStringLiteral("font-size:26px;font-weight:750;color:#f4f3f8;"));
    hardwareBanner_ = new QLabel(
        tr("One catalogue for Romy-managed models. Select a model to manage its installations, assignments and lifecycle."),
        this);
    hardwareBanner_->setObjectName(QStringLiteral("pageSubtitle"));
    hardwareBanner_->setWordWrap(true);
    headerText->addWidget(eyebrow);
    headerText->addWidget(title);
    headerText->addWidget(hardwareBanner_);
    auto *refreshButton = new QPushButton(tr("Refresh"), this);
    refreshButton->setObjectName(QStringLiteral("secondaryBtn"));
    header->addLayout(headerText, 1);
    header->addWidget(refreshButton, 0, Qt::AlignVCenter);
    root->addLayout(header);

    modelStoreSummaryLabel_ = new QLabel(tr("Model storage: loading configured root and capacity…"), this);
    modelStoreSummaryLabel_->setObjectName(QStringLiteral("connectionStatus"));
    modelStoreSummaryLabel_->setWordWrap(true);
    root->addWidget(modelStoreSummaryLabel_);

    catalogFilterToolbar_ = new QWidget(this);
    auto *toolbar = new QHBoxLayout(catalogFilterToolbar_);
    toolbar->setContentsMargins(0, 0, 0, 0);
    toolbar->setSpacing(7);
    categoryCombo_ = new QComboBox(this);
    categoryCombo_->addItem(tr("All models"), QString());
    categoryCombo_->addItem(tr("Chat & writing"), QStringLiteral("chat"));
    categoryCombo_->addItem(tr("Coding"), QStringLiteral("code"));
    categoryCombo_->addItem(tr("Image generation"), QStringLiteral("image"));
    categoryCombo_->addItem(tr("Vision"), QStringLiteral("vision"));
    categoryCombo_->addItem(tr("Audio & speech"), QStringLiteral("speech"));
    categoryCombo_->addItem(tr("Knowledge & embeddings"), QStringLiteral("embeddings"));

    filterEdit_ = new QLineEdit(this);
    filterEdit_->setClearButtonEnabled(true);
    filterEdit_->setPlaceholderText(tr("Find a model by name, family, size or capability…"));

    importLocalButton_ = new QPushButton(tr("Import / migrate local model…"), this);
    importLocalButton_->setObjectName(QStringLiteral("secondaryBtn"));
    importLocalButton_->setToolTip(tr("Copy a selected local model into Romy's managed store, verify it, then choose whether the original stays or is removed."));
    toolbar->addWidget(categoryCombo_);
    toolbar->addWidget(filterEdit_, 1);
    toolbar->addWidget(importLocalButton_);
    root->addWidget(catalogFilterToolbar_);

    auto *splitter = new QSplitter(Qt::Horizontal, this);
    splitter->setChildrenCollapsible(false);

    auto *catalogGroup = new QGroupBox(tr("Unified model catalogue"), splitter);
    auto *catalogLayout = new QVBoxLayout(catalogGroup);
    catalogTable_ = new QTableWidget(catalogGroup);
    initCatalogTable(catalogTable_, {
        tr("Model"), tr("Capability"), tr("Size"), tr("Pipe fit"), tr("State"),
        tr("Assigned to"), tr("Provider"), tr("Hardware fit"), tr("Installation details")
    });
    catalogTable_->setSelectionMode(QAbstractItemView::SingleSelection);
    catalogTable_->setSelectionBehavior(QAbstractItemView::SelectRows);
    catalogTable_->setSortingEnabled(false);

    // Let users size the columns themselves. Long model names are the primary
    // identifier in this catalogue, so give that column meaningful initial
    // width instead of allowing ResizeToContents to collapse it.
    auto *catalogHeader = catalogTable_->horizontalHeader();
    catalogHeader->setSectionResizeMode(QHeaderView::Interactive);
    catalogHeader->setStretchLastSection(false);
    catalogHeader->setMinimumSectionSize(56);
    catalogHeader->setToolTip(tr("Drag the dividers between column headings to resize. Your widths are saved."));

    const int initialWidths[] = {300, 118, 88, 136, 132, 176, 110, 220, 260};
    for (int column = 0; column < catalogTable_->columnCount(); ++column) {
        catalogHeader->resizeSection(column, initialWidths[column]);
    }

    // Restore the user's preferred widths and column layout across launches.
    QSettings catalogSettings;
    catalogSettings.beginGroup(QStringLiteral("ui/modelStore"));
    const QByteArray savedHeaderState =
        catalogSettings.value(QStringLiteral("catalogHeaderStateV3")).toByteArray();
    if (!savedHeaderState.isEmpty()) catalogHeader->restoreState(savedHeaderState);
    catalogSettings.endGroup();

    connect(catalogHeader, &QHeaderView::sectionResized, this,
            [catalogHeader](int, int, int) {
        QSettings settings;
        settings.beginGroup(QStringLiteral("ui/modelStore"));
        settings.setValue(QStringLiteral("catalogHeaderStateV3"), catalogHeader->saveState());
        settings.endGroup();
    });

    catalogTabs_ = new QTabBar(catalogGroup);
    catalogTabs_->setExpanding(false);
    catalogTabs_->setDrawBase(false);
    catalogTabs_->addTab(tr("Installed"));
    catalogTabs_->addTab(tr("Get Models"));
    catalogTabs_->addTab(tr("Arena"));

    hideIncompatibleCheck_ = new QCheckBox(
        tr("Hide models that fit none of my pipes"), catalogGroup);
    hideIncompatibleCheck_->setToolTip(
        tr("Only affects Get Models. Installed resources always remain visible."));
    QSettings modelStoreSettings;
    modelStoreSettings.beginGroup(QStringLiteral("ui/modelStore"));
    const int initialView = qBound(0, modelStoreSettings.value(QStringLiteral("catalogView"), 0).toInt(), 2);
    const bool hideIncompatible = modelStoreSettings.value(QStringLiteral("hideIncompatible"), false).toBool();
    modelStoreSettings.endGroup();
    catalogTabs_->setCurrentIndex(initialView);
    hideIncompatibleCheck_->setChecked(hideIncompatible);
    hideIncompatibleCheck_->setVisible(initialView == 1);

    auto *catalogControls = new QHBoxLayout;
    catalogControls->addWidget(catalogTabs_);
    catalogControls->addStretch(1);
    catalogControls->addWidget(hideIncompatibleCheck_);
    catalogLayout->addLayout(catalogControls);

    catalogViewStack_ = new QStackedWidget(catalogGroup);
    catalogViewStack_->addWidget(catalogTable_);

    arenaPage_ = new QWidget(catalogViewStack_);
    auto *arenaLayout = new QVBoxLayout(arenaPage_);
    arenaLayout->setContentsMargins(2, 2, 2, 2);
    arenaLayout->setSpacing(5);

    auto *arenaIntro = new QLabel(
        tr("Hive status comes first. Select installed model copies, run identical role-specific tests, then export the complete evidence package for independent review."),
        arenaPage_);
    arenaIntro->setWordWrap(true);
    arenaIntro->setObjectName(QStringLiteral("pageSubtitle"));
    arenaLayout->addWidget(arenaIntro);

    auto *arenaToolbar = new QHBoxLayout;
    arenaRoleCombo_ = new QComboBox(arenaPage_);
    arenaRoleCombo_->addItem(tr("Coach"), QStringLiteral("coach"));
    arenaRoleCombo_->addItem(tr("Coding"), QStringLiteral("coding"));
    arenaRoleCombo_->addItem(tr("General reasoning"), QStringLiteral("reasoning"));
    arenaRoleCombo_->addItem(tr("General chat"), QStringLiteral("general"));

    arenaRunButton_ = new QPushButton(tr("Run comparison"), arenaPage_);
    arenaRunButton_->setToolTip(tr("Capture the live hive status first, then run the same prompts against each selected installed model copy."));
    arenaRunButton_->setObjectName(QStringLiteral("primaryBtn"));
    arenaExportButton_ = new QPushButton(tr("Export report"), arenaPage_);
    arenaExportButton_->setToolTip(tr("Register the exact prompts and responses with Core, then save the verified evidence package for independent review."));
    arenaExportButton_->setObjectName(QStringLiteral("secondaryBtn"));
    arenaExportButton_->setEnabled(false);
    arenaImportScorecardButton_ = new QPushButton(tr("Import scorecard"), arenaPage_);
    arenaImportScorecardButton_->setToolTip(tr("Import the externally reviewed scorecard. Core checks the run digest and exact hive snapshot."));
    arenaImportScorecardButton_->setObjectName(QStringLiteral("secondaryBtn"));
    arenaApplyButton_ = new QPushButton(tr("Apply review"), arenaPage_);
    arenaApplyButton_->setToolTip(tr("Apply the reviewed role recommendations atomically. Core refuses stale or unverified scorecards."));
    arenaApplyButton_->setObjectName(QStringLiteral("primaryBtn"));
    arenaApplyButton_->setEnabled(false);

    arenaRoleCombo_->setMinimumWidth(155);
    arenaRoleCombo_->setMaximumWidth(205);
    arenaToolbar->setSpacing(6);
    arenaToolbar->addWidget(arenaRoleCombo_, 1);
    arenaToolbar->addWidget(arenaRunButton_);
    arenaToolbar->addWidget(arenaExportButton_);
    arenaToolbar->addWidget(arenaImportScorecardButton_);
    arenaToolbar->addWidget(arenaApplyButton_);
    arenaLayout->addLayout(arenaToolbar);

    arenaCandidatesTable_ = new QTableWidget(arenaPage_);
    initCatalogTable(arenaCandidatesTable_, {
        tr("Run"), tr("Installed model"), tr("Provider / pipe"), tr("Size")
    });
    arenaCandidatesTable_->setColumnWidth(0, 58);
    arenaCandidatesTable_->setColumnWidth(1, 280);
    arenaCandidatesTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::Stretch);
    arenaCandidatesTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    arenaCandidatesTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    arenaLayout->addWidget(arenaCandidatesTable_, 2);

    arenaProgress_ = new QProgressBar(arenaPage_);
    arenaProgress_->setRange(0, 100);
    arenaProgress_->setValue(0);
    arenaProgress_->setVisible(false);
    arenaLayout->addWidget(arenaProgress_);

    arenaStatusLabel_ = new QLabel(
        tr("Choose at least two installed copies. The first exported page will report GPUs, working pipes, runtimes and assignments before showing any model results."),
        arenaPage_);
    arenaStatusLabel_->setWordWrap(true);
    arenaStatusLabel_->setObjectName(QStringLiteral("mutedText"));
    arenaLayout->addWidget(arenaStatusLabel_);

    arenaResultsView_ = new QPlainTextEdit(arenaPage_);
    arenaResultsView_->setReadOnly(true);
    arenaResultsView_->setPlaceholderText(tr("Individual prompts, responses, timing and errors will appear here."));
    arenaResultsView_->setMinimumHeight(100);
    arenaLayout->addWidget(arenaResultsView_, 2);

    catalogViewStack_->addWidget(arenaPage_);
    catalogViewStack_->setCurrentIndex(initialView == 2 ? 1 : 0);
    catalogLayout->addWidget(catalogViewStack_, 1);

    auto *detailGroup = new QGroupBox(tr("Selected model"), splitter);
    detailGroup_ = detailGroup;
    if (initialView == 2) detailGroup_->hide();
    detailGroup->setMinimumWidth(360);
    auto *detailLayout = new QVBoxLayout(detailGroup);
    detailLayout->setSpacing(8);
    detailTitle_ = new QLabel(tr("Choose a model"), detailGroup);
    detailTitle_->setWordWrap(true);
    detailTitle_->setStyleSheet(QStringLiteral("font-size:20px;font-weight:750;color:#f4f3f8;"));
    detailState_ = new QLabel(tr("Catalogue loading"), detailGroup);
    detailState_->setStyleSheet(QStringLiteral("font-weight:750;color:#a78bfa;"));
    detailDescription_ = new QLabel(
        tr("The selected model's artifact, managed installations, compute targets, active use and assignments will appear here."),
        detailGroup);
    detailDescription_->setWordWrap(true);
    detailPlacements_ = new QLabel(QString(), detailGroup);
    detailPlacements_->setWordWrap(true);
    detailPlacements_->setObjectName(QStringLiteral("mutedText"));
    detailAssignments_ = new QLabel(QString(), detailGroup);
    detailAssignments_->setWordWrap(true);
    detailAssignments_->setObjectName(QStringLiteral("mutedText"));
    detailProgress_ = new QProgressBar(detailGroup);
    detailProgress_->setRange(0, 100);
    detailProgress_->setTextVisible(true);
    detailProgress_->setFormat(tr("Operation progress  ·  %p%"));
    detailProgress_->setVisible(false);
    detailLayout->addWidget(detailTitle_);
    detailLayout->addWidget(detailState_);
    detailLayout->addWidget(detailDescription_);
    detailLayout->addWidget(detailProgress_);
    detailLayout->addWidget(detailPlacements_);
    detailLayout->addWidget(detailAssignments_);

    auto *targetLabel = new QLabel(tr("Compute target"), detailGroup);
    targetLabel->setStyleSheet(QStringLiteral("font-weight:700;color:#c4b5fd;"));
    targetCombo_ = new QComboBox(detailGroup);
    targetCombo_->addItem(tr("Romy chooses the best fit"), QString());
    detailLayout->addWidget(targetLabel);
    detailLayout->addWidget(targetCombo_);

    auto *lifecycleRow = new QHBoxLayout;
    installButton_ = new QPushButton(tr("Install model"), detailGroup);
    installButton_->setObjectName(QStringLiteral("primaryBtn"));
    cancelButton_ = new QPushButton(tr("Cancel download"), detailGroup);
    uninstallButton_ = new QPushButton(tr("Remove from Romy"), detailGroup);
    uninstallButton_->setObjectName(QStringLiteral("dangerTextBtn"));
    lifecycleRow->addWidget(installButton_, 1);
    lifecycleRow->addWidget(cancelButton_);
    lifecycleRow->addWidget(uninstallButton_);
    detailLayout->addLayout(lifecycleRow);

    auto *assignmentLabel = new QLabel(tr("Assign to a Romy capability"), detailGroup);
    assignmentLabel->setStyleSheet(QStringLiteral("font-weight:700;color:#c4b5fd;"));
    assignmentCombo_ = new QComboBox(detailGroup);
    auto *assignmentRow = new QHBoxLayout;
    assignButton_ = new QPushButton(tr("Assign"), detailGroup);
    assignButton_->setObjectName(QStringLiteral("secondaryBtn"));
    unassignButton_ = new QPushButton(tr("Unassign"), detailGroup);
    assignmentRow->addWidget(assignButton_);
    assignmentRow->addWidget(unassignButton_);
    detailLayout->addSpacing(6);
    detailLayout->addWidget(assignmentLabel);
    detailLayout->addWidget(assignmentCombo_);
    detailLayout->addLayout(assignmentRow);

    removeOriginalButton_ = new QPushButton(tr("Remove original after verification…"), detailGroup);
    removeOriginalButton_->setObjectName(QStringLiteral("dangerTextBtn"));
    removeOriginalButton_->setToolTip(tr("Only enabled after Romy has independently verified the imported copy."));
    detailLayout->addWidget(removeOriginalButton_);
    detailLayout->addStretch(1);

    splitter->addWidget(catalogGroup);
    splitter->addWidget(detailGroup);
    splitter->setStretchFactor(0, 6);
    splitter->setStretchFactor(1, 4);
    splitter->setSizes({760, 430});
    root->addWidget(splitter, 1);

    statusLabel_ = new QLabel(tr("Connecting to Romy Core…"), this);
    statusLabel_->setWordWrap(true);
    statusLabel_->setObjectName(QStringLiteral("mutedText"));
    root->addWidget(statusLabel_);

    connect(refreshButton, &QPushButton::clicked, this, &CatalogPage::refresh);
    connect(importLocalButton_, &QPushButton::clicked, this, &CatalogPage::openLocalImportDialog);
    connect(catalogTabs_, &QTabBar::currentChanged, this, [this](int index) {
        QSettings settings;
        settings.beginGroup(QStringLiteral("ui/modelStore"));
        settings.setValue(QStringLiteral("catalogView"), index);
        settings.endGroup();
        if (index == 2) {
            catalogViewStack_->setCurrentWidget(arenaPage_);
            detailGroup_->hide();
            hardwareBanner_->hide();
            modelStoreSummaryLabel_->hide();
            catalogFilterToolbar_->hide();
            hideIncompatibleCheck_->hide();
            refreshArenaCandidates();
            refreshArenaReviewStatus();
        } else {
            catalogViewStack_->setCurrentWidget(catalogTable_);
            detailGroup_->show();
            hardwareBanner_->show();
            modelStoreSummaryLabel_->show();
            catalogFilterToolbar_->show();
            hideIncompatibleCheck_->setVisible(index == 1);
            populateCatalog();
        }
    });
    connect(hideIncompatibleCheck_, &QCheckBox::toggled, this, [this](bool checked) {
        QSettings settings;
        settings.beginGroup(QStringLiteral("ui/modelStore"));
        settings.setValue(QStringLiteral("hideIncompatible"), checked);
        settings.endGroup();
        populateCatalog();
    });
    connect(arenaRunButton_, &QPushButton::clicked, this, &CatalogPage::startArenaRun);
    connect(arenaExportButton_, &QPushButton::clicked, this, &CatalogPage::exportArenaReport);
    connect(arenaImportScorecardButton_, &QPushButton::clicked, this, &CatalogPage::importArenaScorecard);
    connect(arenaApplyButton_, &QPushButton::clicked, this, &CatalogPage::applyArenaRecommendations);
    connect(categoryCombo_, qOverload<int>(&QComboBox::currentIndexChanged),
            this, [this](int) { populateCatalog(); });
    connect(filterEdit_, &QLineEdit::textChanged,
            this, [this](const QString &) { populateCatalog(); });
    connect(filterEdit_, &QLineEdit::returnPressed, this, &CatalogPage::searchOllamaLibrary);
    connect(catalogTable_, &QTableWidget::itemSelectionChanged,
            this, &CatalogPage::updateDetailPanel);
    connect(targetCombo_, qOverload<int>(&QComboBox::currentIndexChanged),
            this, [this](int) { updateDetailPanel(); });
    connect(assignmentCombo_, qOverload<int>(&QComboBox::currentIndexChanged),
            this, [this](int) { updateDetailPanel(); });
    connect(installButton_, &QPushButton::clicked, this, [this]() {
        installSelectedItem(targetCombo_ ? targetCombo_->currentData().toString() : QString());
    });
    connect(cancelButton_, &QPushButton::clicked, this, &CatalogPage::cancelSelectedDownload);
    connect(uninstallButton_, &QPushButton::clicked, this, &CatalogPage::uninstallSelectedModel);
    connect(assignButton_, &QPushButton::clicked, this, [this]() {
        if (assignmentCombo_) assignModelToCapability(assignmentCombo_->currentData().toString());
    });
    connect(unassignButton_, &QPushButton::clicked, this, [this]() {
        if (assignmentCombo_) clearModelAssignment(assignmentCombo_->currentData().toString());
    });
    connect(removeOriginalButton_, &QPushButton::clicked, this, &CatalogPage::removeImportedSource);

    if (api_) {
        connect(api_, &CoreApiClient::requestSucceeded, this, &CatalogPage::handleResponse);
        connect(api_, &CoreApiClient::requestFailed, this, &CatalogPage::handleFailure);
    }
    installPollTimer_ = new QTimer(this);
    installPollTimer_->setInterval(2500);
    connect(installPollTimer_, &QTimer::timeout, this, [this]() {
        if (api_ && isVisible()) {
            api_->getJson(QStringLiteral("advisor/catalog"));
            api_->getJson(QStringLiteral("advisor/matrix"));
            api_->getJson(QStringLiteral("models/catalog"));
            api_->getJson(QStringLiteral("models/catalog"));
            api_->getJson(QStringLiteral("models/assignments"));
            api_->getJson(QStringLiteral("manage/imports"));
            refreshInstalledInventory();
        }
    });
    setExpertMode(false);
    if (initialView == 2) {
        hideIncompatibleCheck_->hide();
        hardwareBanner_->hide();
        modelStoreSummaryLabel_->hide();
        catalogFilterToolbar_->hide();
        refreshArenaReviewStatus();
    }
}

void CatalogPage::setExpertMode(bool enabled)
{
    if (!catalogTable_) return;
    catalogTable_->setColumnHidden(6, !enabled);
    catalogTable_->setColumnHidden(7, !enabled);
    catalogTable_->setColumnHidden(8, !enabled);
}

void CatalogPage::refresh()
{
    if (!api_) return;
    statusLabel_->setText(tr("Refreshing the model and tool catalog…"));
    api_->getJson(QStringLiteral("advisor/catalog"));
    api_->getJson(QStringLiteral("models/catalog"));
    api_->getJson(QStringLiteral("settings/model-storage"));
    api_->getJson(QStringLiteral("settings/model-storage/diagnostics"));
    api_->getJson(QStringLiteral("advisor/setup"));
    api_->getJson(QStringLiteral("advisor/matrix"));
    api_->getJson(QStringLiteral("models/assignments"));
    api_->getJson(QStringLiteral("manage/imports"));
    api_->getJson(QStringLiteral("providers"));
    api_->getJson(QStringLiteral("backends"));
    refreshInstalledInventory();
    searchOllamaLibrary();
}

void CatalogPage::refreshInstalledInventory()
{
    if (api_) api_->getJson(QStringLiteral("models"));
}

void CatalogPage::rebuildInstalledInventory()
{
    const AggregatedInstalledInventory inventory = aggregateInstalledModels(
        modelInventoryBackends_, backends_, providers_, true);
    installedRows_ = QJsonArray();
    for (const InstalledModelRow &row : inventory.rows) {
        installedRows_.append(QJsonObject{
            {QStringLiteral("key"), row.key},
            {QStringLiteral("model_id"), row.modelId},
            {QStringLiteral("name"), row.displayName},
            {QStringLiteral("provider"), row.provider},
            {QStringLiteral("size_bytes"), row.sizeBytes},
            {QStringLiteral("family"), row.family},
            {QStringLiteral("parameter_size"), row.parameterSize},
            {QStringLiteral("quantization"), row.quantization},
            {QStringLiteral("format"), row.format},
            {QStringLiteral("store_path"), row.storePath},
            {QStringLiteral("store_label"), row.storeLabel},
            {QStringLiteral("can_delete"), row.canDelete},
            {QStringLiteral("delete_backend_id"), row.primaryDeleteBackendId},
            {QStringLiteral("consumer_backend_ids"), [&row]() {
                QJsonArray ids;
                for (const QString &id : row.consumerBackendIds) ids.append(id);
                return ids;
            }()},
            {QStringLiteral("consumer_pipes"), row.consumerPipeLabels.join(QStringLiteral(", "))}
        });
    }
    populateCatalog();
}

void CatalogPage::handleResponse(const QString &endpoint, const QJsonObject &response)
{
    if (endpoint == QStringLiteral("arena/snapshot") && arenaSnapshotPending_) {
        arenaSnapshotPending_ = false;
        arenaSnapshot_ = response.value(QStringLiteral("snapshot")).toObject();
        const QJsonObject hive = arenaSnapshot_.value(QStringLiteral("hive_status")).toObject();
        const bool canBenchmark = arenaSnapshot_.value(QStringLiteral("complete")).toBool()
            && hive.value(QStringLiteral("can_benchmark")).toBool();
        arenaStatusLabel_->setText(
            tr("Hive first · %1 GPU(s) · %2 working pipe(s) · %3 installed model copies")
                .arg(hive.value(QStringLiteral("gpu_count")).toInt())
                .arg(hive.value(QStringLiteral("working_pipe_count")).toInt())
                .arg(hive.value(QStringLiteral("installed_model_copies")).toInt()));
        if (!canBenchmark) {
            QStringList blockers;
            for (const QJsonValue &value : hive.value(QStringLiteral("blockers")).toArray())
                blockers.append(value.toString());
            arenaRunActive_ = false;
            arenaRunButton_->setEnabled(true);
            arenaStatusLabel_->setText(tr("Arena stopped before testing: %1").arg(blockers.join(QStringLiteral("  "))));
            return;
        }

        QJsonArray resolvedQueue;
        const QJsonArray snapshotCandidates = arenaSnapshot_.value(QStringLiteral("candidates")).toArray();
        for (const QJsonValue &queuedValue : arenaQueue_) {
            const QJsonObject queued = queuedValue.toObject();
            const QString selectedCandidateId = queued.value(QStringLiteral("id")).toString();
            if (selectedCandidateId.isEmpty()) continue;
            for (const QJsonValue &candidateValue : snapshotCandidates) {
                const QJsonObject candidate = candidateValue.toObject();
                if (candidate.value(QStringLiteral("id")).toString() == selectedCandidateId) {
                    resolvedQueue.append(candidate);
                    break;
                }
            }
        }
        if (resolvedQueue.size() != arenaQueue_.size() || resolvedQueue.size() < 2) {
            arenaRunActive_ = false;
            arenaRunButton_->setEnabled(true);
            arenaStatusLabel_->setText(tr("Arena stopped: one or more selected artifact copies changed or disappeared after the selection snapshot. Refresh the hive inventory and select the copies again."));
            return;
        }
        arenaQueue_ = resolvedQueue;
        arenaTotalCalls_ = arenaQueue_.size() * arenaPrompts_.size();
        arenaFinishedCalls_ = 0;
        arenaCandidateIndex_ = 0;
        arenaPromptIndex_ = 0;
        arenaResultsView_->clear();
        runNextArenaPrompt();
        return;
    }

    if (arenaRunActive_ && endpoint == arenaPendingEndpoint_) {
        handleArenaResponse(endpoint, response);
        return;
    }

    if (endpoint == QStringLiteral("arena/runs")) {
        const QString digest = response.value(QStringLiteral("run")).toObject()
            .value(QStringLiteral("evidence_digest")).toString();
        if (digest.isEmpty() || arenaPendingExport_.isEmpty() || arenaPendingExportPath_.isEmpty()) {
            arenaStatusLabel_->setText(tr("Core registered the run but did not return an evidence digest; no report file was written."));
            arenaExportButton_->setEnabled(true);
            return;
        }
        QJsonObject report = arenaPendingExport_;
        report.insert(QStringLiteral("evidence_digest"), digest);
        QSaveFile file(arenaPendingExportPath_);
        const QByteArray bytes = QJsonDocument(report).toJson(QJsonDocument::Indented);
        if (!file.open(QIODevice::WriteOnly) || file.write(bytes) != bytes.size() || !file.commit()) {
            arenaStatusLabel_->setText(tr("Arena run registered, but the evidence file could not be saved: %1").arg(file.errorString()));
            arenaExportButton_->setEnabled(true);
        } else {
            arenaStatusLabel_->setText(tr("Hive snapshot and run evidence registered by Core. Evidence package saved: %1").arg(arenaPendingExportPath_));
            arenaExportButton_->setEnabled(false);
        }
        arenaPendingExport_ = {};
        arenaPendingExportPath_.clear();
        return;
    }

    if (endpoint == QStringLiteral("arena/review/status")) {
        const QJsonObject review = response.value(QStringLiteral("review")).toObject();
        const QString state = review.value(QStringLiteral("state")).toString(QStringLiteral("missing"));
        // Reuse the snapshot returned with review status to populate Arena from
        // Core's exact candidate identities. A later run still captures a new
        // snapshot and must match these IDs exactly before any inference begins.
        arenaSnapshot_ = review.value(QStringLiteral("current_snapshot")).toObject();
        refreshArenaCandidates();
        arenaLatestScorecard_ = review.value(QStringLiteral("latest_scorecard")).toObject();
        const QJsonObject assignments = arenaLatestScorecard_.value(QStringLiteral("recommended_assignments")).toObject();
        arenaApplyButton_->setEnabled(state == QStringLiteral("fresh") && !assignments.isEmpty());
        const QJsonObject hive = arenaSnapshot_.value(QStringLiteral("hive_status")).toObject();
        arenaStatusLabel_->setText(
            tr("Hive: %1 GPU(s) · %2 working pipe(s) · %3 model copies   |   Review: %4 — %5")
                .arg(hive.value(QStringLiteral("gpu_count")).toInt())
                .arg(hive.value(QStringLiteral("working_pipe_count")).toInt())
                .arg(hive.value(QStringLiteral("installed_model_copies")).toInt())
                .arg(state.toUpper(), review.value(QStringLiteral("reason")).toString()));
        return;
    }

    if (endpoint == QStringLiteral("arena/scorecards/import")) {
        const QString cardId = response.value(QStringLiteral("scorecard")).toObject()
            .value(QStringLiteral("id")).toString();
        arenaStatusLabel_->setText(tr("External review scorecard %1 imported. Checking that it matches the current hive…").arg(cardId));
        refreshArenaReviewStatus();
        return;
    }

    if (endpoint == QStringLiteral("arena/scorecards/apply")) {
        const int count = response.value(QStringLiteral("assignments")).toObject().size();
        arenaStatusLabel_->setText(tr("Applied %1 reviewed capability assignment(s) atomically. The configuration has changed; the previous scorecard is now historical.").arg(count));
        api_->getJson(QStringLiteral("models/assignments"));
        refreshArenaReviewStatus();
        return;
    }

    if (endpoint == QStringLiteral("advisor/catalog")) {
        const QJsonObject cat = response.value(QStringLiteral("catalog")).toObject();
        hardwareProfile_ = cat.value(QStringLiteral("hardware_profile")).toObject();
        catalogItems_ = cat.value(QStringLiteral("items")).toArray();
        const int selectable = cat.value(QStringLiteral("selectable_count")).toInt();
        const int incompatible = cat.value(QStringLiteral("incompatible_count")).toInt();
        hardwareBanner_->setText(
            tr("%1 ready to install · %2 blocked by the automatic hardware filter. Installed models remain visible for management.")
                .arg(selectable).arg(incompatible));
        populateCatalog();

        bool anyInstalling = false;
        for (const QJsonValue &importValue : importRecords_) {
            const QString state = importValue.toObject().value(QStringLiteral("status")).toString();
            if (state == QStringLiteral("queued") || state == QStringLiteral("copying")
                || state == QStringLiteral("verifying")) {
                anyInstalling = true;
                break;
            }
        }
        for (const QJsonValue &value : catalogItems_) {
            const QString st = value.toObject().value(QStringLiteral("install_state")).toString();
            if (st == QStringLiteral("installing") || st == QStringLiteral("cancelling")) {
                anyInstalling = true;
                break;
            }
        }
         if (installPollTimer_) {
            if (anyInstalling && !installPollTimer_->isActive()) installPollTimer_->start();
            else if (!anyInstalling && installPollTimer_->isActive()) installPollTimer_->stop();
        }
        return;
    }

    if (endpoint == QStringLiteral("models/catalog")) {
        modelCatalogueEntries_ = response.value(QStringLiteral("catalogue")).toObject()
            .value(QStringLiteral("entries")).toArray();
        populateCatalog();
        return;
    }
    if (endpoint == QStringLiteral("settings/model-storage")) {
        modelStorageSettings_ = response.value(QStringLiteral("model_storage")).toObject();
        const QString rootPath = modelStorageSettings_.value(QStringLiteral("root")).toObject()
            .value(QStringLiteral("path")).toString(tr("not configured"));
        const QJsonArray stores = modelStorageSettings_.value(QStringLiteral("stores")).toArray();
        modelStoreSummaryLabel_->setText(tr("Managed model root: %1   ·   %2 provider store(s) configured")
            .arg(rootPath).arg(stores.size()));
        return;
    }
    if (endpoint == QStringLiteral("settings/model-storage/diagnostics")) {
        const QJsonObject diagnostics = response.value(QStringLiteral("diagnostics")).toObject();
        const QJsonObject root = diagnostics.value(QStringLiteral("root")).toObject();
        const double available = root.value(QStringLiteral("available_bytes")).toDouble();
        const double total = root.value(QStringLiteral("total_bytes")).toDouble();
        if (available > 0.0 && total > 0.0) {
            modelStoreSummaryLabel_->setText(modelStoreSummaryLabel_->text()
                + tr("   ·   %1 free of %2").arg(fmtSize(available), fmtSize(total)));
        }
        return;
    }
    if (endpoint == QStringLiteral("manage/imports/preview")) {
        localImportPreview_ = response.value(QStringLiteral("preview")).toObject();
        const bool safe = localImportPreview_.value(QStringLiteral("safe_to_import")).toBool();
        const QJsonObject inspection = localImportPreview_.value(QStringLiteral("inspection")).toObject();
        const QString format = localImportPreview_.value(QStringLiteral("format")).toString();
        const QString destination = localImportPreview_.value(QStringLiteral("destination_path")).toString();
        const QString detail = inspection.value(QStringLiteral("detail")).toString();
        QString summary = tr("Format: %1\nDestination: %2\n%3")
            .arg(format, destination, detail);
        if (localImportPreviewLabel_) localImportPreviewLabel_->setText(summary);
        if (confirmLocalImportButton_) confirmLocalImportButton_->setEnabled(safe);
        statusLabel_->setText(safe
            ? tr("Local model preview passed. The original file will remain untouched.")
            : tr("This file cannot be imported safely. No files were changed."));
        return;
    }
    if (endpoint == QStringLiteral("manage/imports")) {
        if (response.contains(QStringLiteral("imports"))) {
            importRecords_ = response.value(QStringLiteral("imports")).toArray();
            bool importActive = false;
            for (const QJsonValue &value : importRecords_) {
                const QString state = value.toObject().value(QStringLiteral("status")).toString();
                if (state == QStringLiteral("queued") || state == QStringLiteral("copying")
                    || state == QStringLiteral("verifying")) {
                    importActive = true;
                    break;
                }
            }
            if (installPollTimer_ && importActive && !installPollTimer_->isActive())
                installPollTimer_->start();
            populateCatalog();
            return;
        }
        if (response.contains(QStringLiteral("import"))) {
            const QJsonObject imported = response.value(QStringLiteral("import")).toObject();
            statusLabel_->setText(tr("Import queued (%1). Romy is copying and verifying the managed copy; the original remains untouched.")
                .arg(imported.value(QStringLiteral("id")).toString()));
            if (installPollTimer_ && !installPollTimer_->isActive()) installPollTimer_->start();
            localImportPreview_ = {};
            if (confirmLocalImportButton_) confirmLocalImportButton_->setEnabled(false);
            if (localImportDialog_) localImportDialog_->accept();
            api_->getJson(QStringLiteral("manage/imports"));
            return;
        }
    }
    if (endpoint.startsWith(QStringLiteral("ownership/runtimes/"))) {
        statusLabel_->setText(tr("Romy ownership verification completed for the selected compute pipe."));
        api_->getJson(QStringLiteral("manage/imports"));
        api_->getJson(QStringLiteral("advisor/matrix"));
        return;
    }
    if (endpoint.endsWith(QStringLiteral("/remove-source"))
        && endpoint.startsWith(QStringLiteral("manage/imports/"))) {
        statusLabel_->setText(tr("Original source removed after Core verified the managed copy."));
        api_->getJson(QStringLiteral("manage/imports"));
        refreshInstalledInventory();
        return;
    }
    if (endpoint.startsWith(QStringLiteral("runtime/providers/"))) {
        statusLabel_->setText(tr("Compute pipe operation accepted. Refreshing live status…"));
        api_->getJson(QStringLiteral("advisor/setup"));
        api_->getJson(QStringLiteral("advisor/matrix"));
        return;
    }
    if (endpoint == QStringLiteral("advisor/matrix")) {
        const QJsonObject matrix = response.value(QStringLiteral("matrix")).toObject();
        pipelineEvaluations_ = matrix.value(QStringLiteral("pipelines")).toArray();
        pipelinePairings_ = matrix.value(QStringLiteral("pairings")).toArray();
        const QJsonArray pipes = matrix.value(QStringLiteral("live_pipes")).toArray();
        if (!pipes.isEmpty()) livePipes_ = pipes;
            populateCatalog();
        return;
    }
    if (endpoint == QStringLiteral("models/assignments")) {
        functionCapabilities_ = response.value(QStringLiteral("capabilities")).toArray();
        assignments_ = response.value(QStringLiteral("assignments")).toObject();
        populateCatalog();
        return;
    }
    if (endpoint.startsWith(QStringLiteral("models/assignments/"))) {
        statusLabel_->setText(tr("Core saved the function assignment."));
        api_->getJson(QStringLiteral("models/assignments"));
        return;
    }
    if (endpoint == QStringLiteral("advisor/setup")) {
        livePipes_ = response.value(QStringLiteral("setup")).toObject()
                         .value(QStringLiteral("live_pipes")).toArray();
        return;
    }
    if (endpoint == QStringLiteral("providers")) {
        providers_ = response.value(QStringLiteral("providers")).toArray();
        if (!modelInventoryBackends_.isEmpty()) rebuildInstalledInventory();
        return;
    }
    if (endpoint == QStringLiteral("backends")) {
        backends_ = response.value(QStringLiteral("backends")).toArray();
        if (!modelInventoryBackends_.isEmpty()) rebuildInstalledInventory();
        return;
    }
    if (endpoint == QStringLiteral("models")) {
        modelInventoryBackends_ = response.value(QStringLiteral("backends")).toArray();
        rebuildInstalledInventory();
        if (catalogTabs_ && catalogTabs_->currentIndex() == 2) refreshArenaCandidates();
        statusLabel_->setText(
            tr("%1 installed model(s) · %2 curated models/tools · %3 Library results.")
                .arg(installedRows_.size()).arg(catalogItems_.size()).arg(libraryResults_.size()));
        return;
    }
    if (endpoint == QStringLiteral("catalog/ollama/search")) {
        libraryResults_ = response.value(QStringLiteral("results")).toArray();
        populateCatalog();
        statusLabel_->setText(
            tr("%1 Ollama Library results · installed models and compatible downloads are shown together.")
                .arg(libraryResults_.size()));
        return;
    }
    if (endpoint.startsWith(QStringLiteral("jobs/")) && endpoint.endsWith(QStringLiteral("/cancel"))) {
        statusLabel_->setText(tr("Download cancellation requested."));
        refresh();
        return;
    }
    if (endpoint.endsWith(QStringLiteral("/models/delete"))) {
        statusLabel_->setText(tr("Uninstalled %1. Refreshing catalog…").arg(pendingDeleteModelId_));
        pendingDeleteBackendId_.clear();
        pendingDeleteModelId_.clear();
        refreshInstalledInventory();
        api_->getJson(QStringLiteral("advisor/catalog"));
        api_->getJson(QStringLiteral("models/catalog"));
        return;
    }
    if (endpoint == QStringLiteral("advisor/catalog/install") || endpoint.endsWith(QStringLiteral("/models/install"))) {
        const QJsonObject job = response.value(QStringLiteral("job")).toObject();
        const QString msg = job.value(QStringLiteral("message")).toString();
        const QString st = job.value(QStringLiteral("status")).toString();
        const QString jobModel = job.value(QStringLiteral("model")).toString().trimmed().toLower();
        if (pendingHighlightId_.isEmpty() && !jobModel.isEmpty()) {
            pendingHighlightId_ = jobModel.startsWith(QStringLiteral("model:")) || jobModel.startsWith(QStringLiteral("runtime:"))
                ? jobModel : QStringLiteral("model:") + jobModel;
        }
        statusLabel_->setText(tr("Install started (%1 — %2): %3")
                                  .arg(job.value(QStringLiteral("name")).toString(job.value(QStringLiteral("id")).toString()),
                                       st, msg));
        if (installPollTimer_ && !installPollTimer_->isActive()) installPollTimer_->start();
        refresh();
        return;
    }
}

void CatalogPage::handleFailure(const QString &endpoint, const QString &message)
{
    if (arenaRunActive_ && endpoint == arenaPendingEndpoint_) {
        handleArenaFailure(endpoint, message);
        return;
    }
    if (endpoint == QStringLiteral("arena/snapshot")) {
        arenaSnapshotPending_ = false;
        arenaRunActive_ = false;
        arenaRunButton_->setEnabled(true);
        arenaStatusLabel_->setText(tr("Could not capture a complete hive snapshot: %1").arg(message));
        return;
    }
    if (endpoint == QStringLiteral("arena/runs")) {
        arenaPendingExport_ = {};
        arenaPendingExportPath_.clear();
        arenaExportButton_->setEnabled(true);
        arenaStatusLabel_->setText(tr("Core refused to register this Arena evidence package: %1").arg(message));
        QMessageBox::warning(this, tr("Arena evidence not registered"), message);
        return;
    }
    if (endpoint == QStringLiteral("arena/review/status")) {
        arenaApplyButton_->setEnabled(false);
        arenaStatusLabel_->setText(tr("Review gate could not be verified. Automatic configuration changes remain locked: %1").arg(message));
        return;
    }
    if (endpoint == QStringLiteral("arena/scorecards/import")
        || endpoint == QStringLiteral("arena/scorecards/apply")) {
        arenaApplyButton_->setEnabled(false);
        arenaStatusLabel_->setText(tr("Arena review operation refused: %1").arg(message));
        QMessageBox::warning(this, tr("Arena review refused"), message);
        return;
    }
    if (endpoint.startsWith(QStringLiteral("ownership/runtimes/"))) {
        statusLabel_->setText(tr("Ownership verification failed: %1").arg(message));
        QMessageBox::warning(this, tr("Ownership verification failed"), message);
        return;
    }
    if (endpoint == QStringLiteral("manage/imports/preview")
        || endpoint == QStringLiteral("manage/imports")
        || endpoint.endsWith(QStringLiteral("/remove-source"))) {
        if (localImportPreviewLabel_) localImportPreviewLabel_->setText(tr("Import operation failed: %1").arg(message));
        if (confirmLocalImportButton_) confirmLocalImportButton_->setEnabled(false);
        statusLabel_->setText(tr("Local model import failed: %1").arg(message));
        return;
    }
    if (endpoint.startsWith(QStringLiteral("runtime/providers/"))) {
        statusLabel_->setText(tr("Compute pipe operation failed: %1").arg(message));
        QMessageBox::warning(this, tr("Compute pipe operation failed"), message);
        return;
    }
    if (endpoint == QStringLiteral("models")) {
        statusLabel_->setText(tr("Installed inventory unavailable: %1").arg(message));
        return;
    }
    if (endpoint == QStringLiteral("models/assignments")) {
        statusLabel_->setText(tr("Function assignments unavailable: %1").arg(message));
        return;
    }
    if (endpoint.startsWith(QStringLiteral("models/assignments/"))) {
        statusLabel_->setText(tr("Core rejected the assignment: %1").arg(message));
        QMessageBox::warning(this, tr("Function assignment refused"), message);
        return;
    }
    if (endpoint == QStringLiteral("advisor/catalog")
        || endpoint == QStringLiteral("advisor/catalog/install")
        || endpoint == QStringLiteral("models/catalog")
        || endpoint == QStringLiteral("settings/model-storage")
        || endpoint == QStringLiteral("settings/model-storage/diagnostics")
        || endpoint == QStringLiteral("catalog/ollama/search")
        || endpoint.endsWith(QStringLiteral("/cancel"))
        || endpoint.endsWith(QStringLiteral("/models/install"))) {
        statusLabel_->setText(tr("Error (%1): %2").arg(endpoint, message));
        if (endpoint == QStringLiteral("advisor/catalog/install")) {
            QMessageBox::warning(this, tr("Model Store"), message);
        }
        if (endpoint == QStringLiteral("settings/model-storage"))
            modelStoreSummaryLabel_->setText(tr("Model storage settings unavailable: %1").arg(message));
    }
}

void CatalogPage::populateCatalog()
{
    // Rebuilding the table while a row is selected can emit itemSelectionChanged
    // after visibleItems_ has been cleared. Suppress those intermediate events;
    // the detail panel is refreshed explicitly once the rebuilt selection is ready.
    const QSignalBlocker tableSignals(catalogTable_);
    const QString previousId = selectedCatalogEntry()
        .value(QStringLiteral("item")).toObject()
        .value(QStringLiteral("id")).toString();
    const QString category = categoryCombo_ ? categoryCombo_->currentData().toString() : QString();
    const QString needle = filterEdit_ ? filterEdit_->text().trimmed().toLower() : QString();

    auto normalize = [](QString value) {
        value = value.trimmed().toLower();
        if (value.startsWith(QStringLiteral("model:"))) value.remove(0, 6);
        if (value.startsWith(QStringLiteral("installed:"))) value.remove(0, 10);
        if (value.endsWith(QStringLiteral(":latest"))) value.chop(7);
        return value;
    };
    auto inferCategory = [](const QString &name, const QString &family) {
        const QString value = (name + QLatin1Char(' ') + family).toLower();
        if (value.contains(QStringLiteral("embed"))) return QStringLiteral("embeddings");
        if (value.contains(QStringLiteral("vision")) || value.contains(QStringLiteral("-vl"))
            || value.contains(QStringLiteral("image"))) return QStringLiteral("vision");
        if (value.contains(QStringLiteral("coder")) || value.contains(QStringLiteral("code"))
            || value.contains(QStringLiteral("devstral"))) return QStringLiteral("code");
        if (value.contains(QStringLiteral("speech")) || value.contains(QStringLiteral("audio"))
            || value.contains(QStringLiteral("whisper")) || value.contains(QStringLiteral("kokoro")))
            return QStringLiteral("speech");
        if (value.contains(QStringLiteral("stable-diffusion")) || value.contains(QStringLiteral("flux")))
            return QStringLiteral("image");
        return QStringLiteral("chat");
    };
    auto categoryLabel = [](const QString &value) {
        if (value == QStringLiteral("code")) return QObject::tr("Coding");
        if (value == QStringLiteral("image")) return QObject::tr("Image");
        if (value == QStringLiteral("vision")) return QObject::tr("Vision");
        if (value == QStringLiteral("speech")) return QObject::tr("Audio");
        if (value == QStringLiteral("embeddings")) return QObject::tr("Knowledge");
        return QObject::tr("Chat");
    };
    auto installedFor = [&](const QString &backendId, const QString &modelId) -> QJsonObject {
        for (const QJsonValue &value : installedRows_) {
            const QJsonObject installed = value.toObject();
            const QString id = installed.value(QStringLiteral("model_id")).toString();
            const QStringList consumers = [&]() {
                QStringList out;
                for (const QJsonValue &v : installed.value(QStringLiteral("consumer_backend_ids")).toArray())
                    out.append(v.toString());
                if (out.isEmpty() && !installed.value(QStringLiteral("delete_backend_id")).toString().isEmpty())
                    out.append(installed.value(QStringLiteral("delete_backend_id")).toString());
                return out;
            }();
            const bool backendMatches = backendId.isEmpty() || consumers.contains(backendId)
                || installed.value(QStringLiteral("delete_backend_id")).toString() == backendId;
            if (backendMatches && normalize(id) == normalize(modelId)) return installed;
        }
        return {};
    };
    auto findInstalled = [&](const QString &provider, const QStringList &ids) -> QJsonObject {
        for (const QJsonValue &value : installedRows_) {
            const QJsonObject installed = value.toObject();
            if (!provider.isEmpty()
                && installed.value(QStringLiteral("provider")).toString().compare(provider, Qt::CaseInsensitive) != 0)
                continue;
            const QString modelId = normalize(installed.value(QStringLiteral("model_id")).toString());
            for (const QString &id : ids) {
                const QString candidate = normalize(id);
                if (!candidate.isEmpty() && (candidate == modelId
                    || candidate == normalize(modelId + QStringLiteral(":latest")))) return installed;
            }
        }
        return {};
    };
    auto candidateMatchesArtifact = [&](const QJsonObject &candidate, const QJsonObject &artifact) {
        const QJsonObject item = candidate.value(QStringLiteral("item")).toObject();
        const QString provider = item.value(QStringLiteral("provider")).toString().toLower();
        const QStringList ids{
            item.value(QStringLiteral("install_ref")).toString(),
            item.value(QStringLiteral("name")).toString(),
            item.value(QStringLiteral("id")).toString()
        };
        bool providerSeen = provider.isEmpty();
        for (const QJsonValue &p : artifact.value(QStringLiteral("providers")).toArray()) {
            if (p.toString().compare(provider, Qt::CaseInsensitive) == 0) providerSeen = true;
        }
        const QString singleProvider = artifact.value(QStringLiteral("provider")).toString();
        if (!singleProvider.isEmpty() && singleProvider.compare(provider, Qt::CaseInsensitive) == 0)
            providerSeen = true;
        if (!providerSeen) return false;
        for (const QJsonValue &installValue : artifact.value(QStringLiteral("installations")).toArray()) {
            const QJsonObject install = installValue.toObject();
            if (!provider.isEmpty() && install.value(QStringLiteral("provider")).toString()
                    .compare(provider, Qt::CaseInsensitive) != 0) continue;
            const QString modelId = normalize(install.value(QStringLiteral("model_id")).toString());
            for (const QString &id : ids) {
                if (!id.isEmpty() && normalize(id) == modelId) return true;
            }
        }
        return false;
    };

    QJsonArray merged;
    QSet<QString> representedInstalled;

    // Core's provider-neutral catalogue is authoritative for installed artifact
    // identity: exact digest + format, with all managed installations retained.
    for (const QJsonValue &entryValue : modelCatalogueEntries_) {
        const QJsonObject model = entryValue.toObject();
        const QString modelName = model.value(QStringLiteral("name")).toString();
        const QString family = model.value(QStringLiteral("family")).toString();
        const QJsonArray artifacts = model.value(QStringLiteral("artifacts")).toArray();
        for (int ai = 0; ai < artifacts.size(); ++ai) {
            const QJsonObject artifact = artifacts.at(ai).toObject();
            const QJsonArray installations = artifact.value(QStringLiteral("installations")).toArray();
            if (installations.isEmpty()) continue;

            QJsonObject selectedInstalled;
            for (const QJsonValue &installValue : installations) {
                const QJsonObject install = installValue.toObject();
                const QJsonObject match = installedFor(
                    install.value(QStringLiteral("backend_id")).toString(),
                    install.value(QStringLiteral("model_id")).toString());
                if (!match.isEmpty()) {
                    if (selectedInstalled.isEmpty()) selectedInstalled = match;
                    representedInstalled.insert(match.value(QStringLiteral("key")).toString());
                }
            }

            const QString provider = artifact.value(QStringLiteral("provider")).toString(
                artifact.value(QStringLiteral("providers")).toArray().isEmpty()
                    ? QString() : artifact.value(QStringLiteral("providers")).toArray().first().toString());
            const QJsonObject firstInstall = installations.first().toObject();
            const QString modelId = firstInstall.value(QStringLiteral("model_id")).toString();
            const QString artifactId = model.value(QStringLiteral("id")).toString()
                + QStringLiteral(":") + artifact.value(QStringLiteral("digest")).toString()
                + QStringLiteral(":") + artifact.value(QStringLiteral("format")).toString()
                + QStringLiteral(":") + QString::number(ai);
            QStringList artifactDetails;
            for (const QString &detail : QStringList{
                    family,
                    artifact.value(QStringLiteral("format")).toString(),
                    artifact.value(QStringLiteral("parameter_size")).toString(),
                    artifact.value(QStringLiteral("quantization")).toString()}) {
                if (!detail.trimmed().isEmpty()) artifactDetails.append(detail.trimmed());
            }
            const QString description = artifactDetails.join(QStringLiteral(" · "));

            QJsonObject item{
                {QStringLiteral("id"), QStringLiteral("artifact:") + artifactId},
                {QStringLiteral("name"), modelName.isEmpty() ? modelId : modelName},
                {QStringLiteral("kind"), QStringLiteral("model")},
                {QStringLiteral("category"), inferCategory(modelName, family)},
                {QStringLiteral("provider"), provider},
                {QStringLiteral("install_ref"), modelId},
                {QStringLiteral("weight_bytes"), artifact.value(QStringLiteral("size_bytes")).toDouble()},
                {QStringLiteral("description"), description}
            };
            merged.append(QJsonObject{
                {QStringLiteral("item"), item},
                {QStringLiteral("source"), QStringLiteral("installed")},
                {QStringLiteral("selectable"), false},
                {QStringLiteral("already_installed"), true},
                {QStringLiteral("installed_model"), selectedInstalled},
                {QStringLiteral("installations"), installations},
                {QStringLiteral("artifact"), artifact},
                {QStringLiteral("catalogue_model"), model},
                {QStringLiteral("reason"), description}
            });
        }
    }

    // Add downloadable model definitions to the same catalogue. If the exact
    // provider/model reference is already installed, attach its recommendation
    // and compatibility information to that existing model row.
    for (const QJsonValue &value : catalogItems_) {
        QJsonObject candidate = value.toObject();
        const QJsonObject item = candidate.value(QStringLiteral("item")).toObject();
        if (item.value(QStringLiteral("kind")).toString() != QStringLiteral("model")) continue;
        const QString provider = item.value(QStringLiteral("provider")).toString();
        const QStringList ids{
            item.value(QStringLiteral("install_ref")).toString(),
            item.value(QStringLiteral("name")).toString(),
            item.value(QStringLiteral("id")).toString()
        };

        int matchingRow = -1;
        for (int i = 0; i < merged.size(); ++i) {
            const QJsonObject existing = merged.at(i).toObject();
            if (candidateMatchesArtifact(candidate, existing.value(QStringLiteral("artifact")).toObject())) {
                matchingRow = i;
                break;
            }
        }
        if (matchingRow >= 0) {
            QJsonObject existing = merged.at(matchingRow).toObject();
            existing.insert(QStringLiteral("catalog_item"), item);
            existing.insert(QStringLiteral("catalog_fit"), candidate);
            existing.insert(QStringLiteral("tier_color"), candidate.value(QStringLiteral("tier_color")));
            existing.insert(QStringLiteral("compatibility"), candidate.value(QStringLiteral("compatibility")));
            existing.insert(QStringLiteral("compatible_pipes_count"), candidate.value(QStringLiteral("compatible_pipes_count")));
            existing.insert(QStringLiteral("total_pipes_count"), candidate.value(QStringLiteral("total_pipes_count")));
            existing.insert(QStringLiteral("compatible_pipe_labels"), candidate.value(QStringLiteral("compatible_pipe_labels")));
            existing.insert(QStringLiteral("selectable"), candidate.value(QStringLiteral("selectable")));
            existing.insert(QStringLiteral("reason"), candidate.value(QStringLiteral("reason")));
            merged.replace(matchingRow, existing);
            continue;
        }

        const QJsonObject installed = findInstalled(provider, ids);
        if (!installed.isEmpty()) {
            candidate.insert(QStringLiteral("already_installed"), true);
            candidate.insert(QStringLiteral("installed_model"), installed);
            representedInstalled.insert(installed.value(QStringLiteral("key")).toString());
        }
        candidate.insert(QStringLiteral("source"), QStringLiteral("curated"));
        merged.append(candidate);
    }

    for (const QJsonValue &value : libraryResults_) {
        const QJsonObject result = value.toObject();
        const QString name = result.value(QStringLiteral("name")).toString();
        if (name.trimmed().isEmpty()) continue;
        const QJsonObject item{
            {QStringLiteral("id"), QStringLiteral("model:") + name},
            {QStringLiteral("install_ref"), QStringLiteral("model:") + name},
            {QStringLiteral("name"), name},
            {QStringLiteral("kind"), QStringLiteral("model")},
            {QStringLiteral("category"), inferCategory(name, QString())},
            {QStringLiteral("provider"), QStringLiteral("ollama")},
            {QStringLiteral("description"), result.value(QStringLiteral("summary")).toString()},
            {QStringLiteral("weight_bytes"), result.value(QStringLiteral("estimated_bytes")).toDouble()},
            {QStringLiteral("auto_installable"), true}
        };
        const QJsonObject installed = findInstalled(QStringLiteral("ollama"), {name, QStringLiteral("model:") + name});
        bool exists = false;
        for (const QJsonValue &entryValue : merged) {
            const QJsonObject entry = entryValue.toObject();
            const QJsonObject existingItem = entry.value(QStringLiteral("item")).toObject();
            if (existingItem.value(QStringLiteral("provider")).toString() == QStringLiteral("ollama")
                && normalize(existingItem.value(QStringLiteral("install_ref")).toString()) == normalize(name)) {
                exists = true;
                break;
            }
        }
        if (exists) continue;
        QJsonObject entry{
            {QStringLiteral("item"), item},
            {QStringLiteral("source"), QStringLiteral("ollama_library")},
            {QStringLiteral("selectable"), result.value(QStringLiteral("supported")).toBool(true)},
            {QStringLiteral("already_installed"), !installed.isEmpty()},
            {QStringLiteral("installed_model"), installed},
            {QStringLiteral("compatibility"), result.value(QStringLiteral("compatibility")).toString()},
            {QStringLiteral("tier_color"), result.value(QStringLiteral("tier_color")).toString()},
            {QStringLiteral("compatible_pipes_count"), result.value(QStringLiteral("compatible_pipes_count"))},
            {QStringLiteral("total_pipes_count"), result.value(QStringLiteral("total_pipes_count"))},
            {QStringLiteral("compatible_pipe_labels"), result.value(QStringLiteral("compatible_pipe_labels"))},
            {QStringLiteral("reason"), result.value(QStringLiteral("reason")).toString()},
            {QStringLiteral("library_result"), result}
        };
        merged.append(entry);
        if (!installed.isEmpty()) representedInstalled.insert(installed.value(QStringLiteral("key")).toString());
    }

    // Fallback entries protect visibility if a backend inventory is available
    // before the provider-neutral snapshot has finished loading.
    for (const QJsonValue &value : installedRows_) {
        const QJsonObject installed = value.toObject();
        const QString key = installed.value(QStringLiteral("key")).toString();
        if (representedInstalled.contains(key)) continue;
        const QString name = installed.value(QStringLiteral("name")).toString(
            installed.value(QStringLiteral("model_id")).toString());
        const QString family = installed.value(QStringLiteral("family")).toString();
        const QJsonObject item{
            {QStringLiteral("id"), QStringLiteral("installed:") + installed.value(QStringLiteral("model_id")).toString()},
            {QStringLiteral("name"), name},
            {QStringLiteral("kind"), QStringLiteral("model")},
            {QStringLiteral("category"), inferCategory(name, family)},
            {QStringLiteral("provider"), installed.value(QStringLiteral("provider")).toString()},
            {QStringLiteral("install_ref"), installed.value(QStringLiteral("model_id")).toString()},
            {QStringLiteral("weight_bytes"), installed.value(QStringLiteral("size_bytes")).toDouble()},
            {QStringLiteral("description"), family}
        };
        merged.append(QJsonObject{
            {QStringLiteral("item"), item},
            {QStringLiteral("source"), QStringLiteral("installed")},
            {QStringLiteral("selectable"), false},
            {QStringLiteral("already_installed"), true},
            {QStringLiteral("installed_model"), installed},
            {QStringLiteral("reason"), installed.value(QStringLiteral("store_path")).toString()}
        });
    }

    // Imported per-model copies remain visible beside downloaded artifacts.
    for (const QJsonValue &importValue : importRecords_) {
        const QJsonObject imported = importValue.toObject();
        const QString importId = imported.value(QStringLiteral("id")).toString();
        if (importId.isEmpty()) continue;
        const QString sourcePath = imported.value(QStringLiteral("source_path")).toString();
        const QString destinationPath = imported.value(QStringLiteral("destination_path")).toString();
        const QString name = sourcePath.section(QLatin1Char('/'), -1);
        const QJsonObject item{
            {QStringLiteral("id"), QStringLiteral("import:") + importId},
            {QStringLiteral("name"), name.isEmpty() ? importId : name},
            {QStringLiteral("kind"), QStringLiteral("model")},
            {QStringLiteral("category"), QStringLiteral("import")},
            {QStringLiteral("provider"), imported.value(QStringLiteral("provider")).toString()},
            {QStringLiteral("weight_bytes"), imported.value(QStringLiteral("source_size_bytes")).toDouble()},
            {QStringLiteral("description"), destinationPath}
        };
        merged.append(QJsonObject{
            {QStringLiteral("item"), item},
            {QStringLiteral("source"), QStringLiteral("import")},
            {QStringLiteral("selectable"), false},
            {QStringLiteral("already_installed"), false},
            {QStringLiteral("import_record"), imported},
            {QStringLiteral("reason"), imported.value(QStringLiteral("message")).toString(
                imported.value(QStringLiteral("error")).toString())}
        });
    }

    int installedTabCount = 0;
    int availableTabCount = 0;
    for (const QJsonValue &value : merged) {
        const QJsonObject entry = value.toObject();
        const bool imported = entry.value(QStringLiteral("source")).toString() == QStringLiteral("import");
        if (imported || entry.value(QStringLiteral("already_installed")).toBool()) ++installedTabCount;
        else ++availableTabCount;
    }
    if (catalogTabs_) {
        catalogTabs_->setTabText(0, tr("Installed (%1)").arg(installedTabCount));
        catalogTabs_->setTabText(1, tr("Get Models (%1)").arg(availableTabCount));
    }

    visibleItems_ = QJsonArray();
    catalogTable_->setRowCount(0);
    int restoreRow = -1;
    int highlightRow = -1;
    const QString highlight = pendingHighlightId_.trimmed().toLower();
    const int activeView = catalogTabs_ ? catalogTabs_->currentIndex() : 0;
    const bool hideIncompatible = hideIncompatibleCheck_ && hideIncompatibleCheck_->isChecked();

    for (const QJsonValue &value : merged) {
        const QJsonObject entry = value.toObject();
        const QJsonObject item = entry.value(QStringLiteral("item")).toObject();
        const QString itemName = item.value(QStringLiteral("name")).toString();
        const QString provider = item.value(QStringLiteral("provider")).toString();
        const QString itemCategory = item.value(QStringLiteral("category")).toString();
        const bool isImport = entry.value(QStringLiteral("source")).toString() == QStringLiteral("import");
        const bool isInstalled = entry.value(QStringLiteral("already_installed")).toBool();
        const bool belongsToInstalled = isInstalled || isImport;
        const QString tierColor = entry.value(QStringLiteral("tier_color")).toString();
        const bool selectable = entry.value(QStringLiteral("selectable")).toBool();
        if (activeView == 0 && !belongsToInstalled) continue;
        if (activeView == 1 && belongsToInstalled) continue;
        if (activeView == 1 && hideIncompatible
            && (tierColor == QStringLiteral("red") || !selectable)) continue;
        if (!category.isEmpty() && itemCategory != category) continue;

        const QJsonObject installed = entry.value(QStringLiteral("installed_model")).toObject();
        const QString family = installed.value(QStringLiteral("family")).toString(
            entry.value(QStringLiteral("catalogue_model")).toObject().value(QStringLiteral("family")).toString());
        const QString description = item.value(QStringLiteral("description")).toString();
        const QString detail = entry.value(QStringLiteral("reason")).toString();
        const QString haystack = (itemName + QLatin1Char(' ') + provider + QLatin1Char(' ')
            + description + QLatin1Char(' ') + family + QLatin1Char(' ')
            + itemCategory + QLatin1Char(' ') + detail + QLatin1Char(' ')
            + installed.value(QStringLiteral("store_path")).toString()).toLower();
        if (!needle.isEmpty()) {
            bool matches = true;
            for (const QString &token : needle.split(QLatin1Char(' '), Qt::SkipEmptyParts)) {
                if (!haystack.contains(token)) { matches = false; break; }
            }
            if (!matches) continue;
        }

        visibleItems_.append(entry);
        const int row = catalogTable_->rowCount();
        catalogTable_->insertRow(row);

        const QString installState = entry.value(QStringLiteral("install_state")).toString();
        const double bytes = item.value(QStringLiteral("weight_bytes")).toDouble(
            installed.value(QStringLiteral("size_bytes")).toDouble());
        const QString compatibility = isImport ? tr("Imported copy")
            : isInstalled ? tr("Installed") :
            entry.value(QStringLiteral("compatibility")).toString(selectable ? tr("Compatible") : tr("Unavailable"));
        const QString installMessage = entry.value(QStringLiteral("install_message")).toString();

        QString status;
        if (isImport) {
            const QString importStatus = entry.value(QStringLiteral("import_record")).toObject()
                .value(QStringLiteral("status")).toString();
            status = importStatus == QStringLiteral("verified_retained")
                ? tr("Verified · original retained")
                : importStatus == QStringLiteral("source_removed")
                    ? tr("Migrated · original removed")
                    : tr("Import · %1").arg(importStatus);
        } else if (isInstalled) {
            status = installed.value(QStringLiteral("can_delete")).toBool()
                ? tr("Installed") : tr("In use");
        } else if (installState == QStringLiteral("installing")) {
            status = tr("Downloading");
        } else if (installState == QStringLiteral("cancelling")) {
            status = tr("Cancelling");
        } else if (installState == QStringLiteral("failed")) {
            status = tr("Failed · retry");
        } else {
            status = selectable ? tr("Available") : tr("Incompatible");
        }

        QStringList assignedFunctions;
        const QString installedModel = installed.value(QStringLiteral("model_id")).toString(
            item.value(QStringLiteral("install_ref")).toString());
        const QString installedBackend = installed.value(QStringLiteral("delete_backend_id")).toString();
        for (const QJsonValue &capValue : functionCapabilities_) {
            const QJsonObject cap = capValue.toObject();
            const QString id = cap.value(QStringLiteral("id")).toString();
            const QJsonObject assignment = assignments_.value(id).toObject();
            if (normalize(assignment.value(QStringLiteral("model")).toString()) != normalize(installedModel))
                continue;
            if (!installedBackend.isEmpty()
                && assignment.value(QStringLiteral("backend_id")).toString() != installedBackend)
                continue;
            assignedFunctions.append(cap.value(QStringLiteral("name")).toString(id));
        }

        const QString capabilityText = categoryLabel(itemCategory);
        const QString installationText = installed.value(QStringLiteral("consumer_pipes")).toString().isEmpty()
            ? installed.value(QStringLiteral("store_label")).toString()
            : installed.value(QStringLiteral("consumer_pipes")).toString();
        const int compatibleCount = entry.value(QStringLiteral("compatible_pipes_count")).toInt();
        const int totalCount = entry.value(QStringLiteral("total_pipes_count")).toInt();
        QString pipeFit = tr("Unrated");
        if (isInstalled) pipeFit = tr("Installed");
        else if (isImport) pipeFit = tr("Imported");
        else if (tierColor == QStringLiteral("green"))
            pipeFit = totalCount > 1 ? tr("All %1/%2").arg(compatibleCount).arg(totalCount) : tr("Ready");
        else if (tierColor == QStringLiteral("orange"))
            pipeFit = totalCount > 1 ? tr("%1/%2 pipes").arg(compatibleCount).arg(totalCount) : tr("Tight fit");
        else if (tierColor == QStringLiteral("red") || !selectable) pipeFit = tr("None");
        QList<QTableWidgetItem *> cells{
            roItem(itemName),
            roItem(capabilityText),
            roItem(fmtSize(bytes)),
            roItem(pipeFit),
            roItem(status),
            roItem(assignedFunctions.isEmpty() ? tr("—") : assignedFunctions.join(QStringLiteral(", "))),
            roItem(provider),
            roItem(compatibility + (detail.isEmpty() ? QString() : QStringLiteral(" · ") + detail)),
            roItem(installationText)
        };
        for (int col = 0; col < cells.size(); ++col) {
            if (!isInstalled && !isImport && !selectable)
                cells[col]->setForeground(QBrush(QColor(QStringLiteral("#64748b"))));
            if (col == 3) {
                if (isInstalled || isImport)
                    cells[col]->setForeground(QBrush(QColor(QStringLiteral("#38bdf8"))));
                else if (tierColor == QStringLiteral("green"))
                    cells[col]->setForeground(QBrush(QColor(QStringLiteral("#34d399"))));
                else if (tierColor == QStringLiteral("orange"))
                    cells[col]->setForeground(QBrush(QColor(QStringLiteral("#fbbf24"))));
                else if (tierColor == QStringLiteral("red") || !selectable)
                    cells[col]->setForeground(QBrush(QColor(QStringLiteral("#f87171"))));
            } else if (col == 4) {
                if (isInstalled) cells[col]->setForeground(QBrush(QColor(QStringLiteral("#38bdf8"))));
                else if (installState == QStringLiteral("installing") || installState == QStringLiteral("cancelling"))
                    cells[col]->setForeground(QBrush(QColor(QStringLiteral("#fbbf24"))));
                else if (installState == QStringLiteral("failed"))
                    cells[col]->setForeground(QBrush(QColor(QStringLiteral("#f87171"))));
            } else if (col == 7) {
                if (!isInstalled && tierColor == QStringLiteral("green"))
                    cells[col]->setForeground(QBrush(QColor(QStringLiteral("#34d399"))));
                else if (!isInstalled && tierColor == QStringLiteral("orange"))
                    cells[col]->setForeground(QBrush(QColor(QStringLiteral("#fbbf24"))));
                else if (!isInstalled && tierColor == QStringLiteral("red"))
                    cells[col]->setForeground(QBrush(QColor(QStringLiteral("#f87171"))));
            }
            cells[col]->setToolTip(installMessage.isEmpty() ? detail : installMessage);
            catalogTable_->setItem(row, col, cells[col]);
        }

        if (installState == QStringLiteral("installing") || installState == QStringLiteral("cancelling")) {
            auto *progress = new QProgressBar(catalogTable_);
            progress->setRange(0, 100);
            const int pct = qBound(0, qRound(entry.value(QStringLiteral("install_progress")).toDouble()), 100);
            progress->setValue(pct);
            progress->setTextVisible(true);
            progress->setFormat(pct > 0 ? tr("Downloading  %p%") : tr("Downloading…"));
            progress->setMaximumHeight(20);
            catalogTable_->setCellWidget(row, 4, progress);
        }

        const QString currentId = item.value(QStringLiteral("id")).toString();
        if (currentId == previousId) restoreRow = row;
        const QString idLower = currentId.toLower();
        const QString installRef = item.value(QStringLiteral("install_ref")).toString().toLower();
        if (!highlight.isEmpty() && (idLower == highlight || installRef == highlight
            || idLower == highlight + QStringLiteral(":latest")
            || (QStringLiteral("model:") + installRef) == highlight)) highlightRow = row;
    }

    if (highlightRow >= 0 && highlightRow < catalogTable_->rowCount()) {
        catalogTable_->selectRow(highlightRow);
        catalogTable_->scrollToItem(catalogTable_->item(highlightRow, 0), QAbstractItemView::PositionAtCenter);
        pendingHighlightId_.clear();
    } else if (restoreRow >= 0 && restoreRow < catalogTable_->rowCount()) {
        catalogTable_->selectRow(restoreRow);
    } else if (catalogTable_->rowCount() > 0) {
        catalogTable_->selectRow(0);
    }

    const int installedCount = [&]() {
        int count = 0;
        for (const QJsonValue &v : visibleItems_)
            if (v.toObject().value(QStringLiteral("already_installed")).toBool()) ++count;
        return count;
    }();
    statusLabel_->setText(tr("%1 models in view · %2 installed · %3 curated/downloadable · %4 imported copies")
        .arg(visibleItems_.size()).arg(installedCount).arg(catalogItems_.size()).arg(importRecords_.size()));
    updateDetailPanel();
}

QJsonObject CatalogPage::selectedCatalogEntry() const
{
    if (!catalogTable_ || catalogTable_->currentRow() < 0) return {};
    const int row = catalogTable_->currentRow();
    return row >= 0 && row < visibleItems_.size() ? visibleItems_.at(row).toObject() : QJsonObject{};
}

void CatalogPage::updateDetailPanel()
{
    const QJsonObject entry = selectedCatalogEntry();
    const QJsonObject item = entry.value(QStringLiteral("item")).toObject();
    if (entry.isEmpty() || item.isEmpty()) {
        detailTitle_->setText(tr("Choose a model"));
        detailState_->setText(tr("No model selected"));
        detailDescription_->setText(tr("Select one model to manage its installation, placement and Romy capability assignments."));
        detailPlacements_->clear();
        detailAssignments_->clear();
        detailProgress_->setVisible(false);
        // Resetting the combo changes currentIndex and would re-enter this slot.
        const QSignalBlocker targetSignals(targetCombo_);
        targetCombo_->clear();
        targetCombo_->addItem(tr("Romy chooses the best fit"), QString());
        installButton_->setEnabled(false);
        cancelButton_->setEnabled(false);
        uninstallButton_->setEnabled(false);
        assignButton_->setEnabled(false);
        unassignButton_->setEnabled(false);
        removeOriginalButton_->setVisible(false);
        return;
    }

    const QString name = item.value(QStringLiteral("name")).toString();
    const QString source = entry.value(QStringLiteral("source")).toString();
    const bool isImport = source == QStringLiteral("import");
    const bool isInstalled = entry.value(QStringLiteral("already_installed")).toBool();
    const QString installState = entry.value(QStringLiteral("install_state")).toString();
    const QJsonObject installed = entry.value(QStringLiteral("installed_model")).toObject();
    const QJsonObject fit = entry.value(QStringLiteral("catalog_fit")).toObject();
    const QJsonObject catalogItem = entry.value(QStringLiteral("catalog_item")).toObject();
    const QJsonObject effectiveItem = catalogItem.isEmpty() ? item : catalogItem;
    detailTitle_->setText(name);
    const QString description = item.value(QStringLiteral("description")).toString();
    detailDescription_->setText(description.isEmpty()
        ? tr("Managed model artifact. Provider-native storage and model identity are preserved.")
        : description);

    QString stateText;
    if (isImport) {
        const QString status = entry.value(QStringLiteral("import_record")).toObject()
            .value(QStringLiteral("status")).toString();
        stateText = status == QStringLiteral("verified_retained")
            ? tr("Imported and verified · original retained")
            : status == QStringLiteral("source_removed")
                ? tr("Imported and verified · original removed")
                : tr("Import · %1").arg(status);
    } else if (isInstalled) {
        stateText = installed.value(QStringLiteral("can_delete")).toBool()
            ? tr("Installed in Romy's managed store") : tr("Installed · currently protected");
    } else if (installState == QStringLiteral("installing")) {
        stateText = tr("Download in progress");
    } else if (installState == QStringLiteral("cancelling")) {
        stateText = tr("Cancelling download");
    } else if (installState == QStringLiteral("failed")) {
        stateText = tr("Installation failed · retry available");
    } else {
        stateText = entry.value(QStringLiteral("selectable")).toBool()
            ? tr("Available to install") : tr("Not currently installable");
    }
    detailState_->setText(stateText);

    const QJsonArray installations = entry.value(QStringLiteral("installations")).toArray();
    QStringList placementLines;
    if (isImport) {
        const QJsonObject record = entry.value(QStringLiteral("import_record")).toObject();
        placementLines << tr("Source: %1").arg(record.value(QStringLiteral("source_path")).toString())
                       << tr("Romy copy: %1").arg(record.value(QStringLiteral("destination_path")).toString());
        const QString digest = record.value(QStringLiteral("destination_sha256")).toString();
        if (!digest.isEmpty()) placementLines << tr("Verified SHA-256: %1").arg(digest);
        placementLines << tr("Imported artifact file; not yet registered as a runnable provider model.");
    } else if (!installations.isEmpty()) {
        for (const QJsonValue &value : installations) {
            const QJsonObject installation = value.toObject();
            const QString backendId = installation.value(QStringLiteral("backend_id")).toString();
            const QString modelId = installation.value(QStringLiteral("model_id")).toString();
            QString backendLabel = backendId;
            for (const QJsonValue &backendValue : backends_) {
                const QJsonObject backend = backendValue.toObject();
                if (backend.value(QStringLiteral("id")).toString() == backendId) {
                    backendLabel = backend.value(QStringLiteral("display_label")).toString(
                        backend.value(QStringLiteral("name")).toString(backendId));
                    break;
                }
            }
            placementLines << tr("%1 · %2").arg(installation.value(QStringLiteral("provider")).toString(), backendLabel);
            if (!modelId.isEmpty()) placementLines << tr("  Model ID: %1").arg(modelId);
            for (const QJsonValue &rowValue : installedRows_) {
                const QJsonObject row = rowValue.toObject();
                QStringList consumers;
                for (const QJsonValue &id : row.value(QStringLiteral("consumer_backend_ids")).toArray())
                    consumers.append(id.toString());
                if (row.value(QStringLiteral("model_id")).toString().compare(modelId, Qt::CaseInsensitive) == 0
                    && (consumers.contains(backendId)
                        || row.value(QStringLiteral("delete_backend_id")).toString() == backendId)) {
                    const QString path = row.value(QStringLiteral("store_path")).toString();
                    if (!path.isEmpty()) placementLines << tr("  Store: %1").arg(path);
                    break;
                }
            }
        }
    } else if (!installed.isEmpty()) {
        placementLines << tr("Provider: %1").arg(installed.value(QStringLiteral("provider")).toString())
                       << tr("Compute consumers: %1").arg(installed.value(QStringLiteral("consumer_pipes")).toString())
                       << tr("Store: %1").arg(installed.value(QStringLiteral("store_path")).toString());
    } else {
        placementLines << tr("Not installed. Romy selects a compatible managed target when you install.");
    }
    detailPlacements_->setText(placementLines.join(QLatin1Char('\n')));

    QStringList assigned;
    for (const QJsonValue &capValue : functionCapabilities_) {
        const QJsonObject cap = capValue.toObject();
        const QString capId = cap.value(QStringLiteral("id")).toString();
        const QJsonObject assignment = assignments_.value(capId).toObject();
        if (assignment.isEmpty()) continue;
        bool matches = false;
        for (const QJsonValue &installationValue : installations) {
            const QJsonObject installation = installationValue.toObject();
            if (assignment.value(QStringLiteral("backend_id")).toString()
                    == installation.value(QStringLiteral("backend_id")).toString()
                && assignment.value(QStringLiteral("model")).toString().compare(
                    installation.value(QStringLiteral("model_id")).toString(), Qt::CaseInsensitive) == 0) {
                matches = true;
                break;
            }
        }
        if (installations.isEmpty() && !installed.isEmpty()) {
            matches = assignment.value(QStringLiteral("backend_id")).toString()
                    == installed.value(QStringLiteral("delete_backend_id")).toString()
                && assignment.value(QStringLiteral("model")).toString().compare(
                    installed.value(QStringLiteral("model_id")).toString(), Qt::CaseInsensitive) == 0;
        }
        if (matches) assigned << cap.value(QStringLiteral("name")).toString(capId);
    }
    detailAssignments_->setText(assigned.isEmpty()
        ? tr("No Romy capabilities are assigned to this model.")
        : tr("Assigned capabilities: %1").arg(assigned.join(QStringLiteral(", "))));

    const QString previousTarget = targetCombo_->currentData().toString();
    const QString previousCapability = assignmentCombo_->currentData().toString();
    targetCombo_->blockSignals(true);
    targetCombo_->clear();
    targetCombo_->addItem(isInstalled ? tr("Select an installation…") : tr("Romy chooses the best fit"), QString());
    if (isInstalled && !installations.isEmpty()) {
        for (const QJsonValue &value : installations) {
            const QJsonObject installation = value.toObject();
            const QString backendId = installation.value(QStringLiteral("backend_id")).toString();
            const QString modelId = installation.value(QStringLiteral("model_id")).toString();
            QString label = installation.value(QStringLiteral("provider")).toString()
                + QStringLiteral(" · ") + backendId;
            for (const QJsonValue &backendValue : backends_) {
                const QJsonObject backend = backendValue.toObject();
                if (backend.value(QStringLiteral("id")).toString() == backendId) {
                    label = backend.value(QStringLiteral("display_label")).toString(
                        backend.value(QStringLiteral("name")).toString(backendId));
                    break;
                }
            }
            targetCombo_->addItem(label, backendId + QLatin1Char('\n') + modelId);
        }
    } else if (!isInstalled && !isImport) {
        const QString provider = effectiveItem.value(QStringLiteral("provider")).toString();
        for (const QJsonValue &pipeValue : livePipes_) {
            const QJsonObject pipe = pipeValue.toObject();
            if (!pipe.value(QStringLiteral("managed")).toBool()
                || !pipe.value(QStringLiteral("enabled")).toBool()
                || pipe.value(QStringLiteral("provider")).toString().compare(provider, Qt::CaseInsensitive) != 0)
                continue;
            const QString backendId = pipe.value(QStringLiteral("backend_id")).toString();
            if (backendId.isEmpty()) continue;
            QString label = pipe.value(QStringLiteral("display_label")).toString(
                pipe.value(QStringLiteral("name")).toString(backendId));
            const QString pipeState = pipe.value(QStringLiteral("state")).toString();
            if (!pipeState.isEmpty()) label += QStringLiteral(" · ") + pipeState;
            targetCombo_->addItem(label, backendId);
        }
    }
    int targetIndex = targetCombo_->findData(previousTarget);
    if (targetIndex <= 0 && isInstalled && targetCombo_->count() > 1) targetIndex = 1;
    else if (targetIndex < 0 && targetCombo_->count() > 1) targetIndex = 1;
    targetCombo_->setCurrentIndex(targetIndex < 0 ? 0 : targetIndex);
    targetCombo_->blockSignals(false);

    const QString progressState = isImport
        ? entry.value(QStringLiteral("import_record")).toObject().value(QStringLiteral("status")).toString()
        : installState;
    const bool active = progressState == QStringLiteral("installing")
        || progressState == QStringLiteral("cancelling")
        || progressState == QStringLiteral("queued")
        || progressState == QStringLiteral("copying")
        || progressState == QStringLiteral("verifying");
    detailProgress_->setVisible(active);
    if (active) {
        detailProgress_->setValue(qBound(0, qRound(entry.value(QStringLiteral("install_progress")).toDouble()), 100));
        detailProgress_->setFormat(isImport ? tr("Import / verification · %p%") : tr("Download · %p%"));
    }

    assignmentCombo_->blockSignals(true);
    assignmentCombo_->clear();
    for (const QJsonValue &capValue : functionCapabilities_) {
        const QJsonObject cap = capValue.toObject();
        const QString id = cap.value(QStringLiteral("id")).toString();
        if (id.isEmpty()) continue;
        const QString label = cap.value(QStringLiteral("name")).toString(id);
        const QJsonObject assignment = assignments_.value(id).toObject();
        bool assignedHere = false;
        for (const QJsonValue &installationValue : installations) {
            const QJsonObject installation = installationValue.toObject();
            if (assignment.value(QStringLiteral("model")).toString().compare(
                    installation.value(QStringLiteral("model_id")).toString(), Qt::CaseInsensitive) == 0
                && assignment.value(QStringLiteral("backend_id")).toString()
                    == installation.value(QStringLiteral("backend_id")).toString()) {
                assignedHere = true;
                break;
            }
        }
        if (installations.isEmpty()) {
            assignedHere = assignment.value(QStringLiteral("model")).toString().compare(
                installed.value(QStringLiteral("model_id")).toString(), Qt::CaseInsensitive) == 0
                && assignment.value(QStringLiteral("backend_id")).toString()
                    == installed.value(QStringLiteral("delete_backend_id")).toString();
        }
        assignmentCombo_->addItem(assignedHere ? tr("%1 · assigned here").arg(label) : label, id);
    }
    const int capabilityIndex = assignmentCombo_->findData(previousCapability);
    if (capabilityIndex >= 0) assignmentCombo_->setCurrentIndex(capabilityIndex);
    assignmentCombo_->blockSignals(false);

    const bool installing = installState == QStringLiteral("installing")
        || installState == QStringLiteral("cancelling");
    const bool selectable = entry.value(QStringLiteral("selectable")).toBool()
        || fit.value(QStringLiteral("selectable")).toBool();
    const bool autoInstallable = effectiveItem.value(QStringLiteral("auto_installable")).toBool()
        || source == QStringLiteral("ollama_library");
    installButton_->setVisible(!isInstalled && !installing && !isImport);
    installButton_->setEnabled(!isInstalled && !installing && !isImport && selectable && autoInstallable);
    installButton_->setText(installState == QStringLiteral("failed") ? tr("Retry installation")
        : source == QStringLiteral("ollama_library") ? tr("Download & install") : tr("Install model"));
    uninstallButton_->setText(tr("Uninstall / delete"));
    cancelButton_->setVisible(installing);
    cancelButton_->setEnabled(installState == QStringLiteral("installing")
        && !entry.value(QStringLiteral("install_job_id")).toString().isEmpty());

    const QString target = targetCombo_->currentData().toString();
    QString selectedBackend = installed.value(QStringLiteral("delete_backend_id")).toString();
    QString selectedModel = installed.value(QStringLiteral("model_id")).toString();
    if (target.contains(QLatin1Char('\n'))) {
        const QStringList parts = target.split(QLatin1Char('\n'));
        if (parts.size() >= 2) { selectedBackend = parts.at(0); selectedModel = parts.at(1); }
    }
    QJsonObject selectedStore;
    for (const QJsonValue &rowValue : installedRows_) {
        const QJsonObject row = rowValue.toObject();
        QStringList consumers;
        for (const QJsonValue &id : row.value(QStringLiteral("consumer_backend_ids")).toArray())
            consumers.append(id.toString());
        if (row.value(QStringLiteral("model_id")).toString().compare(selectedModel, Qt::CaseInsensitive) == 0
            && (consumers.contains(selectedBackend)
                || row.value(QStringLiteral("delete_backend_id")).toString() == selectedBackend)) {
            selectedStore = row;
            break;
        }
    }
    uninstallButton_->setVisible(isInstalled && !isImport);
    uninstallButton_->setEnabled(isInstalled && selectedStore.value(QStringLiteral("can_delete")).toBool()
        && !selectedBackend.isEmpty() && !selectedModel.isEmpty());

    const QString selectedCapability = assignmentCombo_->currentData().toString();
    const QJsonObject currentAssignment = assignments_.value(selectedCapability).toObject();
    const bool assignedCurrent = currentAssignment.value(QStringLiteral("model")).toString().compare(
        selectedModel, Qt::CaseInsensitive) == 0
        && currentAssignment.value(QStringLiteral("backend_id")).toString() == selectedBackend;
    const bool canAssign = isInstalled && !isImport && !selectedBackend.isEmpty() && !selectedModel.isEmpty();
    assignButton_->setEnabled(canAssign && !assignedCurrent);
    unassignButton_->setEnabled(canAssign && assignedCurrent);

    const QString importStatus = entry.value(QStringLiteral("import_record")).toObject()
        .value(QStringLiteral("status")).toString();
    removeOriginalButton_->setVisible(isImport);
    removeOriginalButton_->setEnabled(isImport && importStatus == QStringLiteral("verified_retained"));
    statusLabel_->setText(tr("%1 · %2 · %3").arg(name, stateText,
        assigned.isEmpty() ? tr("No capability assignment") : assigned.join(QStringLiteral(", "))));
}

void CatalogPage::cancelSelectedDownload()
{
    if (!api_) return;
    const QJsonObject entry = selectedCatalogEntry();
    const QString jobId = entry.value(QStringLiteral("install_job_id")).toString();
    const QString name = entry.value(QStringLiteral("item")).toObject().value(QStringLiteral("name")).toString();
    if (jobId.isEmpty()) return;
    if (QMessageBox::question(this, tr("Cancel download"),
            tr("Cancel the active download for %1?").arg(name),
            QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel) != QMessageBox::Yes) return;
    statusLabel_->setText(tr("Cancelling %1…").arg(name));
    api_->postJson(QStringLiteral("jobs/") + jobId + QStringLiteral("/cancel"), {});
}

void CatalogPage::removeImportedSource()
{
    if (!api_) return;
    const QJsonObject entry = selectedCatalogEntry();
    const QJsonObject record = entry.value(QStringLiteral("import_record")).toObject();
    if (entry.value(QStringLiteral("source")).toString() != QStringLiteral("import")
        || record.value(QStringLiteral("status")).toString() != QStringLiteral("verified_retained")) return;
    const QString source = record.value(QStringLiteral("source_path")).toString();
    const QString destination = record.value(QStringLiteral("destination_path")).toString();
    const QString id = record.value(QStringLiteral("id")).toString();
    if (id.isEmpty() || source.isEmpty()) return;
    const auto answer = QMessageBox::warning(this, tr("Remove original source file?"),
        tr("Romy has verified the managed copy. Remove the original source as a separate operation?\n\nOriginal: %1\nRomy copy: %2\n\nThis cannot be undone.")
            .arg(source, destination),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) return;
    removeOriginalButton_->setEnabled(false);
    statusLabel_->setText(tr("Rechecking the managed copy before removing the original…"));
    api_->postJson(QStringLiteral("manage/imports/")
        + QString::fromUtf8(QUrl::toPercentEncoding(id))
        + QStringLiteral("/remove-source"),
        QJsonObject{{QStringLiteral("approved"), true},
                    {QStringLiteral("confirm_source_path"), source}});
}

void CatalogPage::openLocalImportDialog()
{
    if (localImportDialog_) {
        localImportDialog_->raise();
        localImportDialog_->activateWindow();
        return;
    }

    localImportDialog_ = new QDialog(this);
    localImportDialog_->setWindowTitle(tr("Migrate a local model into Romy's model store"));
    localImportDialog_->setMinimumWidth(620);
    auto *layout = new QVBoxLayout(localImportDialog_);
    auto *form = new QFormLayout;
    localImportProvider_ = new QComboBox(localImportDialog_);
    localImportProvider_->addItem(tr("llama.cpp · GGUF"), QStringLiteral("llama.cpp"));
    localImportProvider_->addItem(tr("ComfyUI · Safetensors / checkpoint"), QStringLiteral("comfyui"));
    localImportPath_ = new QLineEdit(localImportDialog_);
    localImportPath_->setClearButtonEnabled(true);
    localImportPath_->setPlaceholderText(tr("Choose a local .gguf, .safetensors or checkpoint file"));
    auto *browse = new QPushButton(tr("Browse…"), localImportDialog_);
    auto *pathRow = new QWidget(localImportDialog_);
    auto *pathLayout = new QHBoxLayout(pathRow);
    pathLayout->setContentsMargins(0, 0, 0, 0);
    pathLayout->addWidget(localImportPath_, 1);
    pathLayout->addWidget(browse);
    localImportSubdir_ = new QLineEdit(localImportDialog_);
    localImportSubdir_->setClearButtonEnabled(true);
    localImportSubdir_->setPlaceholderText(tr("Optional managed-store subfolder"));
    form->addRow(tr("Resource type"), localImportProvider_);
    form->addRow(tr("Source file"), pathRow);
    form->addRow(tr("Destination folder"), localImportSubdir_);
    layout->addLayout(form);

    localImportPreviewLabel_ = new QLabel(
        tr("Preview is read-only. Romy verifies format and destination before copying. The original is never removed by the import."),
        localImportDialog_);
    localImportPreviewLabel_->setWordWrap(true);
    localImportPreviewLabel_->setMinimumHeight(72);
    layout->addWidget(localImportPreviewLabel_);

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Close, localImportDialog_);
    auto *preview = buttons->addButton(tr("Preview import"), QDialogButtonBox::ActionRole);
    confirmLocalImportButton_ = buttons->addButton(tr("Import and keep original"), QDialogButtonBox::AcceptRole);
    confirmLocalImportButton_->setObjectName(QStringLiteral("primaryBtn"));
    confirmLocalImportButton_->setEnabled(false);
    layout->addWidget(buttons);

    connect(browse, &QPushButton::clicked, localImportDialog_, [this]() {
        const QString path = QFileDialog::getOpenFileName(localImportDialog_,
            tr("Select a local model file"),
            localImportPath_->text(),
            tr("Model files (*.gguf *.safetensors *.ckpt *.pt *.pth *.bin *.onnx);;All files (*)"));
        if (path.isEmpty()) return;
        localImportPath_->setText(path);
        if (path.endsWith(QStringLiteral(".gguf"), Qt::CaseInsensitive))
            localImportProvider_->setCurrentIndex(0);
        else if (path.endsWith(QStringLiteral(".safetensors"), Qt::CaseInsensitive)
                 || path.endsWith(QStringLiteral(".ckpt"), Qt::CaseInsensitive))
            localImportProvider_->setCurrentIndex(1);
        localImportPreview_ = {};
        confirmLocalImportButton_->setEnabled(false);
    });
    connect(localImportPath_, &QLineEdit::textChanged, localImportDialog_, [this]() {
        localImportPreview_ = {};
        confirmLocalImportButton_->setEnabled(false);
    });
    connect(preview, &QPushButton::clicked, this, &CatalogPage::previewLocalImport);
    connect(confirmLocalImportButton_, &QPushButton::clicked, this, &CatalogPage::confirmLocalImport);
    connect(buttons, &QDialogButtonBox::rejected, localImportDialog_, &QDialog::reject);
    connect(localImportDialog_, &QDialog::finished, this, [this]() {
        localImportDialog_ = nullptr;
        localImportProvider_ = nullptr;
        localImportPath_ = nullptr;
        localImportSubdir_ = nullptr;
        localImportPreviewLabel_ = nullptr;
        confirmLocalImportButton_ = nullptr;
        localImportPreview_ = {};
    });
    localImportDialog_->show();
}

void CatalogPage::previewLocalImport()
{
    if (!api_ || !localImportPath_) return;
    const QString source = localImportPath_->text().trimmed();
    if (source.isEmpty()) {
        localImportPreviewLabel_->setText(tr("Choose a local model file first."));
        return;
    }
    localImportPreview_ = {};
    confirmLocalImportButton_->setEnabled(false);
    localImportPreviewLabel_->setText(tr("Inspecting file and managed destination (read-only)…"));
    QJsonObject payload{
        {QStringLiteral("provider"), localImportProvider_->currentData().toString()},
        {QStringLiteral("source_path"), source}
    };
    const QString subdir = localImportSubdir_->text().trimmed();
    if (!subdir.isEmpty()) payload.insert(QStringLiteral("target_subdir"), subdir);
    api_->postJson(QStringLiteral("manage/imports/preview"), payload);
}

void CatalogPage::confirmLocalImport()
{
    if (!api_ || localImportPreview_.isEmpty()
        || !localImportPreview_.value(QStringLiteral("safe_to_import")).toBool()) return;

    const QString source = localImportPreview_.value(QStringLiteral("source_path")).toString();
    const QString destination = localImportPreview_.value(QStringLiteral("destination_path")).toString();
    if (QMessageBox::question(localImportDialog_, tr("Confirm local model import"),
            tr("Copy and verify this file into Romy's managed model store?\n\nSource (left untouched): %1\nManaged copy: %2\n\nThe original can only be removed later, as a separate operation, after Romy verifies the copy.")
                .arg(source, destination),
            QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel) != QMessageBox::Yes) return;

    QJsonObject payload{
        {QStringLiteral("provider"), localImportPreview_.value(QStringLiteral("provider")).toString()},
        {QStringLiteral("source_path"), source},
        {QStringLiteral("approved"), true}
    };
    const QString subdir = localImportSubdir_->text().trimmed();
    if (!subdir.isEmpty()) payload.insert(QStringLiteral("target_subdir"), subdir);
    confirmLocalImportButton_->setEnabled(false);
    localImportPreviewLabel_->setText(tr("Import queued. Copying and SHA-256 verification are in progress…"));
    api_->postJson(QStringLiteral("manage/imports"), payload);
}

void CatalogPage::assignModelToCapability(const QString &capabilityId)
{
    if (!api_ || capabilityId.trimmed().isEmpty()) return;
    const QJsonObject entry = selectedCatalogEntry();
    if (!entry.value(QStringLiteral("already_installed")).toBool()) return;
    const QJsonObject installed = entry.value(QStringLiteral("installed_model")).toObject();
    const QString target = targetCombo_ ? targetCombo_->currentData().toString() : QString();
    QString backendId = installed.value(QStringLiteral("delete_backend_id")).toString();
    QString modelId = installed.value(QStringLiteral("model_id")).toString();
    if (target.contains(QLatin1Char('\n'))) {
        const QStringList parts = target.split(QLatin1Char('\n'));
        if (parts.size() >= 2) { backendId = parts.at(0); modelId = parts.at(1); }
    }
    if (backendId.isEmpty() || modelId.isEmpty()) {
        QMessageBox::warning(this, tr("Cannot assign model"),
            tr("Select one managed installation of this model before assigning it."));
        return;
    }
    api_->putJson(QStringLiteral("models/assignments/")
        + QString::fromUtf8(QUrl::toPercentEncoding(capabilityId)),
        QJsonObject{{QStringLiteral("backend_id"), backendId},
                    {QStringLiteral("model"), modelId}});
    statusLabel_->setText(tr("Assigning %1 to %2…")
        .arg(entry.value(QStringLiteral("item")).toObject().value(QStringLiteral("name")).toString(),
             capabilityId));
}

void CatalogPage::clearModelAssignment(const QString &capabilityId)
{
    if (!api_ || capabilityId.trimmed().isEmpty()) return;
    const QJsonObject entry = selectedCatalogEntry();
    const QJsonObject installed = entry.value(QStringLiteral("installed_model")).toObject();
    const QJsonObject assignment = assignments_.value(capabilityId).toObject();
    if (assignment.isEmpty()) return;

    const QString target = targetCombo_ ? targetCombo_->currentData().toString() : QString();
    QString backendId = installed.value(QStringLiteral("delete_backend_id")).toString();
    QString modelId = installed.value(QStringLiteral("model_id")).toString();
    if (target.contains(QLatin1Char('\n'))) {
        const QStringList parts = target.split(QLatin1Char('\n'));
        if (parts.size() >= 2) { backendId = parts.at(0); modelId = parts.at(1); }
    }
    if (assignment.value(QStringLiteral("backend_id")).toString() != backendId
        || assignment.value(QStringLiteral("model")).toString().compare(modelId, Qt::CaseInsensitive) != 0)
        return;

    QString capabilityName = capabilityId;
    for (const QJsonValue &value : functionCapabilities_) {
        const QJsonObject capability = value.toObject();
        if (capability.value(QStringLiteral("id")).toString() == capabilityId) {
            capabilityName = capability.value(QStringLiteral("name")).toString(capabilityId);
            break;
        }
    }
    if (QMessageBox::question(this, tr("Remove assignment"),
            tr("Remove %1 from %2?").arg(
                entry.value(QStringLiteral("item")).toObject().value(QStringLiteral("name")).toString(),
                capabilityName),
            QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel) != QMessageBox::Yes) return;
    api_->deleteJson(QStringLiteral("models/assignments/")
        + QString::fromUtf8(QUrl::toPercentEncoding(capabilityId)));
    statusLabel_->setText(tr("Removing the %1 assignment…").arg(capabilityName));
}

void CatalogPage::installSelectedItem(const QString &requestedBackendId)
{
    if (!api_) return;
    const QJsonObject entry = selectedCatalogEntry();
    if (entry.isEmpty() || entry.value(QStringLiteral("already_installed")).toBool()
        || !entry.value(QStringLiteral("selectable")).toBool()) return;

    const QJsonObject item = entry.value(QStringLiteral("item")).toObject();
    const QJsonObject fit = entry.value(QStringLiteral("catalog_fit")).toObject();
    const QJsonObject catalogItem = entry.value(QStringLiteral("catalog_item")).toObject();
    const QString source = entry.value(QStringLiteral("source")).toString();
    const QString name = item.value(QStringLiteral("name")).toString().trimmed();
    QString backendId = requestedBackendId.trimmed();
    if (backendId.isEmpty() && targetCombo_) backendId = targetCombo_->currentData().toString();
    if (backendId.isEmpty()) backendId = entry.value(QStringLiteral("best_pipe_id")).toString();
    if (name.isEmpty()) return;

    const QString reason = fit.value(QStringLiteral("reason")).toString(
        entry.value(QStringLiteral("reason")).toString());
    QString confirmation = tr("Install %1 into Romy's managed model store?\n\nTarget: %2\nEstimated size: %3\n\nRomy will use the provider adapter and verify the managed installation.")
        .arg(name, backendId.isEmpty() ? tr("Automatic best fit") : backendId,
             fmtSize(item.value(QStringLiteral("weight_bytes")).toDouble()));
    if (!reason.isEmpty()) confirmation += QStringLiteral("\n\n") + reason;
    if (QMessageBox::question(this, tr("Install model"), confirmation,
            QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel) != QMessageBox::Yes) return;

    QJsonObject payload{{QStringLiteral("approved"), true}};
    if (source == QStringLiteral("ollama_library")) {
        const QJsonObject result = entry.value(QStringLiteral("library_result")).toObject();
        payload.insert(QStringLiteral("item_id"), QStringLiteral("model:") + name);
        payload.insert(QStringLiteral("summary_hint"), result.value(QStringLiteral("summary")).toString());
        payload.insert(QStringLiteral("estimated_bytes"), result.value(QStringLiteral("estimated_bytes")).toDouble());
    } else {
        QString itemId = catalogItem.value(QStringLiteral("id")).toString();
        if (itemId.isEmpty()) itemId = item.value(QStringLiteral("id")).toString();
        if (itemId.isEmpty()) itemId = fit.value(QStringLiteral("item")).toObject()
            .value(QStringLiteral("id")).toString();
        payload.insert(QStringLiteral("item_id"), itemId);
    }
    if (!backendId.isEmpty() && item.value(QStringLiteral("provider")).toString() == QStringLiteral("ollama"))
        payload.insert(QStringLiteral("backend_id"), backendId);

    pendingHighlightId_ = source == QStringLiteral("ollama_library")
        ? QStringLiteral("model:") + name.toLower()
        : item.value(QStringLiteral("id")).toString().toLower();
    statusLabel_->setText(tr("Starting installation for %1…").arg(name));
    api_->postJson(QStringLiteral("advisor/catalog/install"), payload);
}

void CatalogPage::uninstallSelectedModel()
{
    if (!api_) return;
    const QJsonObject entry = selectedCatalogEntry();
    const QJsonObject item = entry.value(QStringLiteral("item")).toObject();
    const QJsonObject installed = entry.value(QStringLiteral("installed_model")).toObject();
    if (!entry.value(QStringLiteral("already_installed")).toBool()) return;

    const QString target = targetCombo_ ? targetCombo_->currentData().toString() : QString();
    QString backendId = installed.value(QStringLiteral("delete_backend_id")).toString();
    QString model = installed.value(QStringLiteral("model_id")).toString();
    if (target.contains(QLatin1Char('\n'))) {
        const QStringList parts = target.split(QLatin1Char('\n'));
        if (parts.size() >= 2) { backendId = parts.at(0); model = parts.at(1); }
    }

    QJsonObject selectedStore;
    for (const QJsonValue &value : installedRows_) {
        const QJsonObject row = value.toObject();
        QStringList consumers;
        for (const QJsonValue &id : row.value(QStringLiteral("consumer_backend_ids")).toArray())
            consumers.append(id.toString());
        if (row.value(QStringLiteral("model_id")).toString().compare(model, Qt::CaseInsensitive) == 0
            && (consumers.contains(backendId)
                || row.value(QStringLiteral("delete_backend_id")).toString() == backendId)) {
            selectedStore = row;
            break;
        }
    }
    if (backendId.isEmpty() || model.isEmpty() || selectedStore.isEmpty()
        || !selectedStore.value(QStringLiteral("can_delete")).toBool()) {
        QMessageBox::information(this, tr("Model is protected"),
            tr("Romy Core has not confirmed that this installation can be removed. It may be active, assigned, or not managed by Romy."));
        return;
    }

    const QString confirmation = tr("Remove this managed installation?\n\nProvider: %1\nCompute target: %2\nStore: %3\n\nCore checks active jobs, runtime residency, assignments and shared-store consumers before deleting.")
        .arg(selectedStore.value(QStringLiteral("provider")).toString(), backendId,
             selectedStore.value(QStringLiteral("store_path")).toString());
    if (QMessageBox::warning(this, tr("Remove %1 from Romy?").arg(item.value(QStringLiteral("name")).toString(model)),
            confirmation, QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel) != QMessageBox::Yes) return;

    pendingDeleteBackendId_ = backendId;
    pendingDeleteModelId_ = model;
    statusLabel_->setText(tr("Removing %1…").arg(model));
    api_->postJson(QStringLiteral("backends/") + QString::fromUtf8(QUrl::toPercentEncoding(backendId))
        + QStringLiteral("/models/delete"),
        QJsonObject{{QStringLiteral("model"), model}, {QStringLiteral("approved"), true}});
}

void CatalogPage::searchOllamaLibrary()
{
    if (!api_) return;
    const QString query = filterEdit_->text().trimmed();
    if (query.isEmpty()) {
        statusLabel_->setText(tr("Browsing the Ollama Library and installed inventory…"));
        api_->getJson(QStringLiteral("catalog/ollama/search"));
        return;
    }
    QUrlQuery params;
    params.addQueryItem(QStringLiteral("q"), query);
    statusLabel_->setText(tr("Searching the Ollama Library for '%1'…").arg(query));
    api_->getJson(QStringLiteral("catalog/ollama/search"), params);
}


void CatalogPage::refreshArenaCandidates()
{
    if (!arenaCandidatesTable_) return;
    arenaCandidatesTable_->setRowCount(0);

    // Build the selectable rows from Core's live hive snapshot, not from the
    // aggregated inventory. The snapshot assigns a stable ID to each exact
    // provider/backend/model/digest/format installation. Keeping that complete
    // object in UserRole prevents two artifacts with the same model name on one
    // pipe from being confused during evidence registration.
    const QJsonArray snapshotCandidates = arenaSnapshot_.value(QStringLiteral("candidates")).toArray();
    for (const QJsonValue &value : snapshotCandidates) {
        const QJsonObject candidate = value.toObject();
        const QString candidateId = candidate.value(QStringLiteral("id")).toString();
        const QString modelId = candidate.value(QStringLiteral("model_id")).toString();
        const QString modelName = candidate.value(QStringLiteral("name")).toString(modelId);
        const QString provider = candidate.value(QStringLiteral("provider")).toString();
        const QString backendId = candidate.value(QStringLiteral("backend_id")).toString();
        const QString pipeName = candidate.value(QStringLiteral("backend_name")).toString(backendId);
        if (candidateId.isEmpty() || modelId.isEmpty() || backendId.isEmpty()) continue;

        const int row = arenaCandidatesTable_->rowCount();
        arenaCandidatesTable_->insertRow(row);
        auto *include = new QTableWidgetItem;
        include->setFlags(Qt::ItemIsEnabled | Qt::ItemIsSelectable | Qt::ItemIsUserCheckable);
        include->setCheckState(Qt::Unchecked);
        include->setToolTip(tr("Include this exact installed artifact copy. Digest: %1 · Format: %2")
            .arg(candidate.value(QStringLiteral("artifact_digest")).toString(),
                 candidate.value(QStringLiteral("format")).toString()));
        include->setData(Qt::UserRole, QJsonDocument(candidate).toJson(QJsonDocument::Compact));
        arenaCandidatesTable_->setItem(row, 0, include);
        arenaCandidatesTable_->setItem(row, 1, roItem(modelName));
        arenaCandidatesTable_->setItem(row, 2, roItem(provider + QStringLiteral(" · ") + pipeName));
        arenaCandidatesTable_->setItem(row, 3, roItem(fmtSize(candidate.value(QStringLiteral("size_bytes")).toDouble())));
    }

    const bool haveSnapshot = !arenaSnapshot_.isEmpty();
    const QJsonObject hive = arenaSnapshot_.value(QStringLiteral("hive_status")).toObject();
    const bool benchmarkReady = haveSnapshot
        && arenaSnapshot_.value(QStringLiteral("complete")).toBool()
        && hive.value(QStringLiteral("can_benchmark")).toBool();
    if (!haveSnapshot) {
        arenaStatusLabel_->setText(tr("Loading the live hive inventory and exact installed model copies…"));
    } else if (!benchmarkReady) {
        QStringList blockers;
        for (const QJsonValue &value : hive.value(QStringLiteral("blockers")).toArray())
            blockers.append(value.toString());
        arenaStatusLabel_->setText(tr("Arena is not ready: %1").arg(blockers.join(QStringLiteral("  "))));
    } else {
        arenaStatusLabel_->setText(tr("%1 exact installed model copy/copies available for comparison. Select at least two.")
            .arg(arenaCandidatesTable_->rowCount()));
    }
    arenaRunButton_->setEnabled(!arenaRunActive_ && benchmarkReady
        && arenaCandidatesTable_->rowCount() >= 2);
}

void CatalogPage::refreshArenaReviewStatus()
{
    if (!api_ || !arenaStatusLabel_) return;
    arenaStatusLabel_->setText(tr("Reading hive status and checking whether an external review scorecard is current…"));
    api_->getJson(QStringLiteral("arena/review/status"));
}

void CatalogPage::startArenaRun()
{
    if (!api_ || arenaRunActive_) return;

    QJsonArray selected;
    for (int row = 0; row < arenaCandidatesTable_->rowCount(); ++row) {
        const QTableWidgetItem *check = arenaCandidatesTable_->item(row, 0);
        if (!check || check->checkState() != Qt::Checked) continue;
        const QByteArray raw = check->data(Qt::UserRole).toByteArray();
        const QJsonDocument doc = QJsonDocument::fromJson(raw);
        if (doc.isObject()) selected.append(doc.object());
    }
    if (selected.size() < 2) {
        QMessageBox::information(this, tr("Model Arena"),
            tr("Select at least two installed model copies to compare."));
        return;
    }
    if (selected.size() > 10) {
        QMessageBox::information(this, tr("Model Arena"),
            tr("A single shootout is limited to ten model copies so each receives the same bounded test set. Run another comparison for the remaining models."));
        return;
    }

    arenaRole_ = arenaRoleCombo_->currentData().toString();
    arenaPrompts_ = arenaPromptsForRole(arenaRole_);
    if (arenaPrompts_.isEmpty()) return;
    arenaQueue_ = selected;
    arenaRunResults_ = QJsonArray();
    arenaRunStartedAt_ = QDateTime::currentDateTimeUtc();
    arenaRunId_.clear();
    arenaCandidateIndex_ = 0;
    arenaPromptIndex_ = 0;
    arenaFinishedCalls_ = 0;
    arenaTotalCalls_ = 0;
    arenaSnapshot_ = {};
    arenaRunActive_ = true;
    arenaSnapshotPending_ = true;
    arenaPendingEndpoint_.clear();
    arenaRunButton_->setEnabled(false);
    arenaExportButton_->setEnabled(false);
    arenaProgress_->setValue(0);
    arenaProgress_->setVisible(true);
    arenaStatusLabel_->setText(tr("Capturing hive status before running models. No model tests have started yet."));
    arenaResultsView_->clear();
    arenaResultsView_->appendPlainText(tr("STEP 1 · Capturing the live hive configuration…"));
    api_->getJson(QStringLiteral("arena/snapshot"));
}

void CatalogPage::runNextArenaPrompt()
{
    if (!arenaRunActive_ || !api_) return;
    if (arenaCandidateIndex_ >= arenaQueue_.size()) {
        finishArenaRun();
        return;
    }
    if (arenaPromptIndex_ >= arenaPrompts_.size()) {
        ++arenaCandidateIndex_;
        arenaPromptIndex_ = 0;
        runNextArenaPrompt();
        return;
    }

    const QJsonObject candidate = arenaQueue_.at(arenaCandidateIndex_).toObject();
    const QJsonObject prompt = arenaPrompts_.at(arenaPromptIndex_).toObject();
    const QString backendId = candidate.value(QStringLiteral("backend_id")).toString();
    const QString modelId = candidate.value(QStringLiteral("model_id")).toString();
    if (backendId.isEmpty() || modelId.isEmpty()) {
        handleArenaFailure(QString(), tr("An Arena candidate has no backend or model identifier."));
        return;
    }

    const QString encodedBackend = QString::fromUtf8(QUrl::toPercentEncoding(backendId));
    arenaPendingEndpoint_ = QStringLiteral("connectors/") + encodedBackend + QStringLiteral("/inference/chat");
    QJsonArray messages;
    messages.append(QJsonObject{
        {QStringLiteral("role"), QStringLiteral("system")},
        {QStringLiteral("content"),
         QStringLiteral("You are taking a standardized model evaluation. Follow the user's prompt exactly. Do not mention the evaluation or its rubric. Do not invent facts. Return the answer only in the format requested.") }
    });
    messages.append(QJsonObject{
        {QStringLiteral("role"), QStringLiteral("user")},
        {QStringLiteral("content"), prompt.value(QStringLiteral("prompt")).toString()}
    });

    QJsonObject request{
        {QStringLiteral("model"), modelId},
        {QStringLiteral("messages"), messages},
        {QStringLiteral("temperature"), 0.1},
        {QStringLiteral("top_p"), 0.9},
        {QStringLiteral("max_tokens"), arenaRole_ == QStringLiteral("coding") ? 1400 : 900}
    };
    arenaStatusLabel_->setText(
        tr("Testing %1 · %2 · %3/%4")
            .arg(candidate.value(QStringLiteral("name")).toString(modelId),
                 prompt.value(QStringLiteral("name")).toString())
            .arg(arenaFinishedCalls_ + 1).arg(arenaTotalCalls_));
    arenaRequestTimer_.start();
    api_->postJson(arenaPendingEndpoint_, request);
}

void CatalogPage::handleArenaResponse(const QString &endpoint, const QJsonObject &response)
{
    Q_UNUSED(endpoint);
    const QJsonObject result = response.value(QStringLiteral("result")).toObject();
    const QJsonObject candidate = arenaQueue_.at(arenaCandidateIndex_).toObject();
    const QJsonObject prompt = arenaPrompts_.at(arenaPromptIndex_).toObject();
    const QJsonObject message = result.value(QStringLiteral("message")).toObject();
    const QString answer = message.value(QStringLiteral("content")).toString(
        result.value(QStringLiteral("output")).toString(result.value(QStringLiteral("text")).toString()));
    const QJsonObject usage = result.value(QStringLiteral("usage")).toObject();

    QJsonObject record{
        {QStringLiteral("candidate"), candidate},
        {QStringLiteral("prompt_id"), prompt.value(QStringLiteral("id"))},
        {QStringLiteral("prompt_name"), prompt.value(QStringLiteral("name"))},
        {QStringLiteral("prompt"), prompt.value(QStringLiteral("prompt"))},
        {QStringLiteral("rubric"), prompt.value(QStringLiteral("rubric"))},
        {QStringLiteral("response"), answer},
        {QStringLiteral("elapsed_ms"), static_cast<qint64>(arenaRequestTimer_.elapsed())},
        {QStringLiteral("finish_reason"), result.value(QStringLiteral("finish_reason"))},
        {QStringLiteral("usage"), usage},
        {QStringLiteral("error"), answer.trimmed().isEmpty() ? tr("Model returned no assistant text.") : QString()},
        {QStringLiteral("ok"), !answer.trimmed().isEmpty()}
    };
    arenaRunResults_.append(record);
    arenaResultsView_->appendPlainText(
        QStringLiteral("[%1] %2 · %3 · %4 ms · %5 prompt token(s) / %6 completion token(s)")
            .arg(candidate.value(QStringLiteral("name")).toString(),
                 prompt.value(QStringLiteral("name")).toString())
            .arg(arenaRequestTimer_.elapsed())
            .arg(usage.value(QStringLiteral("prompt_tokens")).toInt())
            .arg(usage.value(QStringLiteral("completion_tokens")).toInt()));
    arenaResultsView_->appendPlainText(answer.left(6000));
    arenaResultsView_->appendPlainText(QString(72, QLatin1Char('-')));

    ++arenaFinishedCalls_;
    arenaProgress_->setValue(arenaTotalCalls_ > 0 ? (arenaFinishedCalls_ * 100) / arenaTotalCalls_ : 0);
    ++arenaPromptIndex_;
    runNextArenaPrompt();
}

void CatalogPage::handleArenaFailure(const QString &endpoint, const QString &message)
{
    Q_UNUSED(endpoint);
    QJsonObject candidate;
    QJsonObject prompt;
    if (arenaCandidateIndex_ < arenaQueue_.size()) candidate = arenaQueue_.at(arenaCandidateIndex_).toObject();
    if (arenaPromptIndex_ < arenaPrompts_.size()) prompt = arenaPrompts_.at(arenaPromptIndex_).toObject();
    arenaRunResults_.append(QJsonObject{
        {QStringLiteral("candidate"), candidate},
        {QStringLiteral("prompt_id"), prompt.value(QStringLiteral("id"))},
        {QStringLiteral("prompt_name"), prompt.value(QStringLiteral("name"))},
        {QStringLiteral("prompt"), prompt.value(QStringLiteral("prompt"))},
        {QStringLiteral("rubric"), prompt.value(QStringLiteral("rubric"))},
        {QStringLiteral("elapsed_ms"), static_cast<qint64>(arenaRequestTimer_.elapsed())},
        {QStringLiteral("error"), message},
        {QStringLiteral("ok"), false}
    });
    arenaResultsView_->appendPlainText(
        tr("[FAILED] %1 · %2 · %3").arg(candidate.value(QStringLiteral("name")).toString(),
            prompt.value(QStringLiteral("name")).toString(), message));
    ++arenaFinishedCalls_;
    arenaProgress_->setValue(arenaTotalCalls_ > 0 ? (arenaFinishedCalls_ * 100) / arenaTotalCalls_ : 0);
    ++arenaPromptIndex_;
    runNextArenaPrompt();
}

void CatalogPage::finishArenaRun()
{
    arenaRunActive_ = false;
    arenaSnapshotPending_ = false;
    arenaPendingEndpoint_.clear();
    arenaRunButton_->setEnabled(true);
    arenaExportButton_->setEnabled(!arenaRunResults_.isEmpty());
    arenaProgress_->setValue(100);
    arenaRunId_ = arenaSnapshot_.value(QStringLiteral("snapshot_id")).toString()
        + QStringLiteral("-") + arenaRunStartedAt_.toString(QStringLiteral("yyyyMMddTHHmmssZ"));
    arenaResultsView_->appendPlainText(tr("RUN COMPLETE · %1 result(s). Export the evidence package and bring it here for independent review.")
        .arg(arenaRunResults_.size()));
    arenaStatusLabel_->setText(
        tr("Tests complete · %1 model copies · %2 requests · no assignments were changed.")
            .arg(arenaQueue_.size()).arg(arenaRunResults_.size()));
    refreshArenaReviewStatus();
}

void CatalogPage::exportArenaReport()
{
    if (arenaSnapshot_.isEmpty() || arenaRunResults_.isEmpty() || !api_) return;
    const QString defaultName = QStringLiteral("romy-arena-%1.json")
        .arg(QDateTime::currentDateTimeUtc().toString(QStringLiteral("yyyyMMdd-HHmmss")));
    const QString path = QFileDialog::getSaveFileName(
        this, tr("Export Arena evidence package"), defaultName,
        tr("JSON evidence package (*.json)"));
    if (path.isEmpty()) return;

    QJsonObject run{
        {QStringLiteral("id"), arenaRunId_},
        {QStringLiteral("role"), arenaRole_},
        {QStringLiteral("started_at"), arenaRunStartedAt_.toString(Qt::ISODateWithMs)},
        {QStringLiteral("finished_at"), QDateTime::currentDateTimeUtc().toString(Qt::ISODateWithMs)},
        {QStringLiteral("candidates"), arenaQueue_},
        {QStringLiteral("prompts"), arenaPrompts_},
        {QStringLiteral("results"), arenaRunResults_}
    };
    QJsonObject report{
        {QStringLiteral("schema_version"), 1},
        {QStringLiteral("hive_status"), arenaSnapshot_.value(QStringLiteral("hive_status"))},
        {QStringLiteral("snapshot"), arenaSnapshot_},
        {QStringLiteral("run"), run}
    };
    arenaPendingExport_ = report;
    arenaPendingExportPath_ = path;
    arenaExportButton_->setEnabled(false);
    arenaStatusLabel_->setText(tr("Registering the complete prompt/response evidence with Core and verifying that the hive has not changed…"));
    api_->postJson(QStringLiteral("arena/runs"), report);
}

void CatalogPage::importArenaScorecard()
{
    const QString path = QFileDialog::getOpenFileName(
        this, tr("Import external Arena scorecard"), QString(),
        tr("Arena scorecard (*.json);;JSON files (*.json)"));
    if (path.isEmpty()) return;
    QFile file(path);
    if (!file.open(QIODevice::ReadOnly)) {
        QMessageBox::warning(this, tr("Import Arena scorecard"), file.errorString());
        return;
    }
    QJsonParseError parseError;
    const QJsonDocument doc = QJsonDocument::fromJson(file.readAll(), &parseError);
    file.close();
    if (parseError.error != QJsonParseError::NoError || !doc.isObject()) {
        QMessageBox::warning(this, tr("Import Arena scorecard"),
            tr("The selected file is not a valid JSON scorecard."));
        return;
    }
    const QJsonObject outer = doc.object();
    const QJsonObject card = outer.value(QStringLiteral("scorecard")).isObject()
        ? outer.value(QStringLiteral("scorecard")).toObject() : outer;
    const QString snapshotId = card.value(QStringLiteral("snapshot_id")).toString();
    const QString summary = card.value(QStringLiteral("summary")).toString();
    if (snapshotId.isEmpty() || summary.isEmpty()) {
        QMessageBox::warning(this, tr("Import Arena scorecard"),
            tr("The scorecard must include snapshot_id and summary."));
        return;
    }
    if (QMessageBox::question(this, tr("Confirm external review"),
            tr("Import this independent review into Romy?\n\nHive snapshot: %1\n\n%2\n\nRomy will verify that the scorecard matches the current hardware, pipes, runtimes, installed model copies and assignments. A stale or incomplete review will be refused.")
                .arg(snapshotId, summary),
            QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel) != QMessageBox::Yes) return;

    api_->postJson(QStringLiteral("arena/scorecards/import"), QJsonObject{
        {QStringLiteral("approved"), true},
        {QStringLiteral("scorecard"), card}
    });
    arenaStatusLabel_->setText(tr("Submitting the reviewed scorecard to Core for snapshot and candidate verification…"));
}

void CatalogPage::applyArenaRecommendations()
{
    if (arenaLatestScorecard_.isEmpty()) return;
    const QJsonObject recommendations = arenaLatestScorecard_
        .value(QStringLiteral("recommended_assignments")).toObject();
    if (recommendations.isEmpty()) {
        QMessageBox::information(this, tr("No recommendations to apply"),
            tr("This scorecard has no explicit capability assignments."));
        return;
    }
    QStringList lines;
    for (auto it = recommendations.constBegin(); it != recommendations.constEnd(); ++it)
        lines.append(QStringLiteral("%1  ←  %2").arg(it.key(), it.value().toString()));
    const QString cardId = arenaLatestScorecard_.value(QStringLiteral("id")).toString();
    if (QMessageBox::question(this, tr("Apply reviewed model recommendations"),
            tr("Apply all recommendations from the current independent scorecard?\n\n%1\n\nCore will re-check each installed model and commit the complete assignment set in one transaction. If the hive changed or any candidate is missing, nothing will be changed.")
                .arg(lines.join(QStringLiteral("\n"))),
            QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel) != QMessageBox::Yes) return;
    api_->postJson(QStringLiteral("arena/scorecards/apply"), QJsonObject{
        {QStringLiteral("approved"), true},
        {QStringLiteral("scorecard_id"), cardId},
        {QStringLiteral("assignments"), recommendations}
    });
    arenaApplyButton_->setEnabled(false);
    arenaStatusLabel_->setText(tr("Applying only the explicit recommendations in the imported scorecard…"));
}

