#include "memory_page.h"
#include "core_api_client.h"

#include <QBrush>
#include <QCheckBox>
#include <QColor>
#include <QComboBox>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFile>
#include <QFileDialog>
#include <QFileInfo>
#include <QFormLayout>
#include <QGroupBox>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QScrollArea>
#include <QSplitter>
#include <QTabWidget>
#include <QTableWidget>
#include <QTableWidgetItem>
#include <QUrlQuery>
#include <QVBoxLayout>

namespace {

QTableWidgetItem *makeCell(const QString &text)
{
    auto *item = new QTableWidgetItem(text);
    item->setFlags(item->flags() & ~Qt::ItemIsEditable);
    return item;
}

void setupTable(QTableWidget *t, const QStringList &headers)
{
    t->setColumnCount(headers.size());
    t->setHorizontalHeaderLabels(headers);
    t->setSelectionBehavior(QAbstractItemView::SelectRows);
    t->setSelectionMode(QAbstractItemView::SingleSelection);
    t->setEditTriggers(QAbstractItemView::NoEditTriggers);
    t->setAlternatingRowColors(true);
    t->verticalHeader()->setVisible(false);
    t->horizontalHeader()->setStretchLastSection(true);
}

QString fmtBytes(double b)
{
    if (b <= 0.0) {
        return QStringLiteral("0 B");
    }
    if (b < 1024.0) {
        return QStringLiteral("%1 B").arg(static_cast<qint64>(b));
    }
    if (b < 1024.0 * 1024.0) {
        return QStringLiteral("%1 KiB").arg(b / 1024.0, 0, 'f', 1);
    }
    if (b < 1024.0 * 1024.0 * 1024.0) {
        return QStringLiteral("%1 MiB").arg(b / (1024.0 * 1024.0), 0, 'f', 1);
    }
    return QStringLiteral("%1 GiB").arg(b / (1024.0 * 1024.0 * 1024.0), 0, 'f', 2);
}

QJsonArray splitTags(const QString &raw)
{
    QJsonArray out;
    for (const QString &part : raw.split(QLatin1Char(','), Qt::SkipEmptyParts)) {
        const QString clean = part.trimmed();
        if (!clean.isEmpty()) {
            out.append(clean);
        }
    }
    return out;
}

QString joinTags(const QJsonArray &arr)
{
    QStringList list;
    for (const QJsonValue &v : arr) {
        const QString s = v.toString().trimmed();
        if (!s.isEmpty()) {
            list << s;
        }
    }
    return list.join(QStringLiteral(", "));
}

} // namespace

MemoryPage::MemoryPage(CoreApiClient *api, QWidget *parent)
    : QWidget(parent),
      api_(api)
{
    buildUi();
    setExpertMode(false);

    if (api_) {
        connect(api_, &CoreApiClient::requestSucceeded, this, &MemoryPage::handleResponse);
        connect(api_, &CoreApiClient::requestFailed, this, &MemoryPage::handleFailure);
    }
}

void MemoryPage::buildUi()
{
    auto *layout = new QVBoxLayout(this);
    layout->setContentsMargins(0, 0, 0, 0);
    layout->setSpacing(10);

    // Header
    auto *headerRow = new QHBoxLayout();
    auto *titleCol = new QVBoxLayout();
    auto *title = new QLabel(tr("Memory & Knowledge"), this);
    title->setObjectName(QStringLiteral("heroTitle"));
    everydaySummaryLabel_ = new QLabel(
        tr("Build curated topic Knowledge Bases for Romy to draw from during chat, and inspect Romy's multi-tier RAM, SSD, and archive memory."),
        this);
    everydaySummaryLabel_->setWordWrap(true);
    titleCol->addWidget(title);
    titleCol->addWidget(everydaySummaryLabel_);
    headerRow->addLayout(titleCol, 1);

    refreshBtn_ = new QPushButton(tr("Refresh"), this);
    connect(refreshBtn_, &QPushButton::clicked, this, &MemoryPage::refresh);
    headerRow->addWidget(refreshBtn_);
    layout->addLayout(headerRow);

    // Compact 4-tier live summary strip
    auto *cardsRow = new QHBoxLayout();
    auto makeCard = [&](const QString &heading, QLabel **bodyOut) {
        auto *box = new QGroupBox(heading, this);
        auto *v = new QVBoxLayout(box);
        v->setContentsMargins(8, 6, 8, 6);
        auto *lbl = new QLabel(tr("Loading…"), box);
        lbl->setWordWrap(true);
        v->addWidget(lbl);
        *bodyOut = lbl;
        cardsRow->addWidget(box, 1);
    };
    makeCard(tr("Fast Working Memory (RAM)"), &ramCardLabel_);
    makeCard(tr("Persistent Memory (SSD)"), &warmCardLabel_);
    makeCard(tr("Knowledge Bases"), &kbCardLabel_);
    makeCard(tr("Long-Term Archive"), &deepCardLabel_);
    layout->addLayout(cardsRow);

    statusBannerLabel_ = new QLabel(this);
    statusBannerLabel_->setWordWrap(true);
    statusBannerLabel_->setVisible(false);
    layout->addWidget(statusBannerLabel_);

    tabs_ = new QTabWidget(this);
    tabs_->addTab(buildKnowledgeBuilderTab(tabs_), tr("Knowledge Base Builder"));
    tabs_->addTab(buildMemoryTiersTab(tabs_), tr("Memory && Tiers"));
    layout->addWidget(tabs_, 1);
}

QWidget *MemoryPage::buildKnowledgeBuilderTab(QWidget *parent)
{
    auto *page = new QWidget(parent);
    auto *root = new QVBoxLayout(page);
    root->setContentsMargins(6, 8, 6, 6);

    auto *splitter = new QSplitter(Qt::Horizontal, page);
    splitter->setHandleWidth(6);

    // LEFT: Curated Topic Knowledge Bases
    auto *leftBox = new QGroupBox(tr("Topic Knowledge Bases"), splitter);
    auto *leftLay = new QVBoxLayout(leftBox);

    newCollectionBtn_ = new QPushButton(tr("+ New Knowledge Base…"), leftBox);
    newCollectionBtn_->setObjectName(QStringLiteral("primaryBtn"));
    connect(newCollectionBtn_, &QPushButton::clicked, this, [this]() { openCreateOrEditCollectionDialog(false); });
    leftLay->addWidget(newCollectionBtn_);

    collectionsTable_ = new QTableWidget(leftBox);
    setupTable(collectionsTable_, {tr("Topic"), tr("Chat Recall"), tr("Items")});
    collectionsTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::Stretch);
    collectionsTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    collectionsTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    connect(collectionsTable_, &QTableWidget::itemSelectionChanged, this, &MemoryPage::refreshSelectedCollectionDocs);
    leftLay->addWidget(collectionsTable_, 1);

    auto *colBtns = new QHBoxLayout();
    editCollectionBtn_ = new QPushButton(tr("Edit…"), leftBox);
    toggleCollectionBtn_ = new QPushButton(tr("Pause / Activate"), leftBox);
    deleteCollectionBtn_ = new QPushButton(tr("Delete"), leftBox);
    editCollectionBtn_->setEnabled(false);
    toggleCollectionBtn_->setEnabled(false);
    deleteCollectionBtn_->setEnabled(false);
    connect(editCollectionBtn_, &QPushButton::clicked, this, [this]() { openCreateOrEditCollectionDialog(true); });
    connect(toggleCollectionBtn_, &QPushButton::clicked, this, &MemoryPage::toggleSelectedCollectionEnabled);
    connect(deleteCollectionBtn_, &QPushButton::clicked, this, &MemoryPage::deleteSelectedCollection);
    colBtns->addWidget(editCollectionBtn_);
    colBtns->addWidget(toggleCollectionBtn_);
    colBtns->addWidget(deleteCollectionBtn_);
    leftLay->addLayout(colBtns);

    // RIGHT: Curated Items & Recall Tester for Selected Topic KB
    auto *rightBox = new QGroupBox(tr("Curated Topic Contents"), splitter);
    auto *rightLay = new QVBoxLayout(rightBox);

    topicHeaderLabel_ = new QLabel(tr("All Knowledge Bases"), rightBox);
    topicHeaderLabel_->setObjectName(QStringLiteral("heroTitle"));
    topicMetaLabel_ = new QLabel(
        tr("Create a Topic Knowledge Base on the left (e.g. \"Gentoo Tuning\", \"3D Printing\", \"Home Lab\") and add notes, documents, folders, or visual references to build a focused knowledge set."),
        rightBox);
    topicMetaLabel_->setWordWrap(true);
    rightLay->addWidget(topicHeaderLabel_);
    rightLay->addWidget(topicMetaLabel_);

    auto *curateBar = new QHBoxLayout();
    addKnowledgeBtn_ = new QPushButton(tr("+ Add Note…"), rightBox);
    addKnowledgeBtn_->setObjectName(QStringLiteral("primaryBtn"));
    importFilesBtn_ = new QPushButton(tr("Import Files…"), rightBox);
    importFolderBtn_ = new QPushButton(tr("Import Folder…"), rightBox);
    addVisualRefBtn_ = new QPushButton(tr("Add Visual Reference…"), rightBox);
    connect(addKnowledgeBtn_, &QPushButton::clicked, this, &MemoryPage::openAddKnowledgeDialog);
    connect(importFilesBtn_, &QPushButton::clicked, this, &MemoryPage::importFilesToKnowledge);
    connect(importFolderBtn_, &QPushButton::clicked, this, &MemoryPage::importFolderToKnowledge);
    connect(addVisualRefBtn_, &QPushButton::clicked, this, &MemoryPage::addVisualReferenceToKnowledge);
    curateBar->addWidget(addKnowledgeBtn_);
    curateBar->addWidget(importFilesBtn_);
    curateBar->addWidget(importFolderBtn_);
    curateBar->addWidget(addVisualRefBtn_);
    curateBar->addStretch(1);
    rightLay->addLayout(curateBar);

    auto *rightSplitter = new QSplitter(Qt::Vertical, rightBox);
    rightSplitter->setChildrenCollapsible(true);
    rightSplitter->setHandleWidth(6);

    auto *docsPane = new QWidget(rightSplitter);
    auto *docsLay = new QVBoxLayout(docsPane);
    docsLay->setContentsMargins(0, 0, 0, 0);
    docsLay->setSpacing(6);

    kbTable_ = new QTableWidget(docsPane);
    setupTable(kbTable_, {tr("Title"), tr("Topic"), tr("Version"), tr("Source"), tr("Excerpt")});
    kbTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::Interactive);
    kbTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    kbTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    kbTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    kbTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::Stretch);
    kbTable_->setColumnWidth(0, 280);
    connect(kbTable_, &QTableWidget::itemSelectionChanged, this, [this]() {
        const bool has = !selectedDocId().isEmpty();
        editDocBtn_->setEnabled(has);
        deleteDocBtn_->setEnabled(has);
    });
    connect(kbTable_, &QTableWidget::cellDoubleClicked, this, [this](int, int) {
        openEditSelectedDocument();
    });
    docsLay->addWidget(kbTable_, 1);

    auto *docBar = new QHBoxLayout();
    editDocBtn_ = new QPushButton(tr("View / Edit (New Version)…"), docsPane);
    deleteDocBtn_ = new QPushButton(tr("Remove Item"), docsPane);
    deleteDocBtn_->setObjectName(QStringLiteral("dangerBtn"));
    editDocBtn_->setEnabled(false);
    deleteDocBtn_->setEnabled(false);
    connect(editDocBtn_, &QPushButton::clicked, this, &MemoryPage::openEditSelectedDocument);
    connect(deleteDocBtn_, &QPushButton::clicked, this, &MemoryPage::deleteSelectedDocument);
    docBar->addWidget(editDocBtn_);
    docBar->addWidget(deleteDocBtn_);
    docBar->addStretch(1);
    docsLay->addLayout(docBar);

    // Live Recall Preview for Selected Topic KB (resizable/collapsible bottom pane)
    auto *recallPane = new QWidget(rightSplitter);
    auto *recallLay = new QVBoxLayout(recallPane);
    recallLay->setContentsMargins(0, 4, 0, 0);
    recallLay->setSpacing(6);

    auto *testRow = new QHBoxLayout();
    topicSearchEdit_ = new QLineEdit(recallPane);
    topicSearchEdit_->setClearButtonEnabled(true);
    topicSearchEdit_->setPlaceholderText(tr("Test what Romy recalls from this Knowledge Base (type a question or keywords)…"));
    topicSearchBtn_ = new QPushButton(tr("Test Recall"), recallPane);
    connect(topicSearchBtn_, &QPushButton::clicked, this, &MemoryPage::runTopicRecallPreview);
    connect(topicSearchEdit_, &QLineEdit::returnPressed, this, &MemoryPage::runTopicRecallPreview);
    testRow->addWidget(topicSearchEdit_, 1);
    testRow->addWidget(topicSearchBtn_);
    recallLay->addLayout(testRow);

    topicRecallPreview_ = new QPlainTextEdit(recallPane);
    topicRecallPreview_->setReadOnly(true);
    topicRecallPreview_->setPlaceholderText(tr("Recall preview results and exact source citations will appear here."));
    recallLay->addWidget(topicRecallPreview_, 1);

    rightSplitter->addWidget(docsPane);
    rightSplitter->addWidget(recallPane);
    rightSplitter->setStretchFactor(0, 3);
    rightSplitter->setStretchFactor(1, 1);
    rightSplitter->setSizes({380, 150});
    rightLay->addWidget(rightSplitter, 1);

    splitter->addWidget(leftBox);
    splitter->addWidget(rightBox);
    splitter->setStretchFactor(0, 1);
    splitter->setStretchFactor(1, 2);
    splitter->setSizes({300, 660});

    root->addWidget(splitter, 1);
    return page;
}

QWidget *MemoryPage::buildMemoryTiersTab(QWidget *parent)
{
    auto *container = new QWidget(parent);
    auto *layout = new QVBoxLayout(container);
    layout->setContentsMargins(6, 8, 6, 6);
    layout->setSpacing(8);

    // Quick Actions Bar
    auto *actionsRow = new QHBoxLayout();
    consolidateBtn_ = new QPushButton(tr("Consolidate Active Memory"), container);
    consolidateBtn_->setObjectName(QStringLiteral("primaryBtn"));
    lifecycleBtn_ = new QPushButton(tr("Run Tier Lifecycle Pass"), container);
    connect(consolidateBtn_, &QPushButton::clicked, this, &MemoryPage::triggerConsolidation);
    connect(lifecycleBtn_, &QPushButton::clicked, this, &MemoryPage::triggerLifecycle);
    actionsRow->addWidget(consolidateBtn_);
    actionsRow->addWidget(lifecycleBtn_);
    actionsRow->addStretch(1);
    layout->addLayout(actionsRow);

    auto *tiersSplitter = new QSplitter(Qt::Vertical, container);
    tiersSplitter->setChildrenCollapsible(true);
    tiersSplitter->setHandleWidth(6);

    // Remembered Items & Visual Memories
    auto *recBox = new QGroupBox(tr("Remembered Context && Visual Creations"), tiersSplitter);
    auto *recLayout = new QVBoxLayout(recBox);
    auto *filterRow = new QHBoxLayout();
    searchEdit_ = new QLineEdit(recBox);
    searchEdit_->setPlaceholderText(tr("Search memories, preferences, or visual captions…"));
    searchEdit_->setClearButtonEnabled(true);
    tierFilterCombo_ = new QComboBox(recBox);
    tierFilterCombo_->addItem(tr("All Tiers"), QStringLiteral("all"));
    tierFilterCombo_->addItem(tr("Hot (RAM)"), QStringLiteral("hot"));
    tierFilterCombo_->addItem(tr("Warm (SSD)"), QStringLiteral("warm"));
    tierFilterCombo_->addItem(tr("Deep (Archive)"), QStringLiteral("deep"));
    auto *searchBtn = new QPushButton(tr("Search"), recBox);
    connect(searchBtn, &QPushButton::clicked, this, &MemoryPage::refresh);
    connect(searchEdit_, &QLineEdit::returnPressed, this, &MemoryPage::refresh);
    connect(tierFilterCombo_, QOverload<int>::of(&QComboBox::currentIndexChanged), this, &MemoryPage::refresh);

    filterRow->addWidget(searchEdit_, 1);
    filterRow->addWidget(tierFilterCombo_);
    filterRow->addWidget(searchBtn);
    recLayout->addLayout(filterRow);

    recordsTable_ = new QTableWidget(recBox);
    setupTable(recordsTable_, {tr("Title"), tr("Type"), tr("Tier"), tr("Reuses"), tr("Pinned"), tr("Details")});
    recLayout->addWidget(recordsTable_, 1);

    auto *recActions = new QHBoxLayout();
    pinRecordBtn_ = new QPushButton(tr("Pin / Unpin Selected"), recBox);
    promoteRecordBtn_ = new QPushButton(tr("Stage in Hot RAM"), recBox);
    demoteRecordBtn_ = new QPushButton(tr("Move to Deep Archive"), recBox);
    connect(pinRecordBtn_, &QPushButton::clicked, this, &MemoryPage::togglePinSelectedRecord);
    connect(promoteRecordBtn_, &QPushButton::clicked, this, &MemoryPage::promoteSelectedRecord);
    connect(demoteRecordBtn_, &QPushButton::clicked, this, &MemoryPage::demoteSelectedRecord);
    recActions->addWidget(pinRecordBtn_);
    recActions->addWidget(promoteRecordBtn_);
    recActions->addWidget(demoteRecordBtn_);
    recActions->addStretch(1);
    recLayout->addLayout(recActions);

    // Expert-Only: 5-Layer Diagnostics Table
    layersExpertBox_ = new QGroupBox(tr("Expert · 5-Layer Storage && tmpfs Diagnostics"), tiersSplitter);
    auto *layersLayout = new QVBoxLayout(layersExpertBox_);
    layersTable_ = new QTableWidget(layersExpertBox_);
    setupTable(layersTable_, {tr("Layer"), tr("Medium"), tr("State"), tr("Items"), tr("Size / Cap"), tr("Path / Notes")});
    layersLayout->addWidget(layersTable_, 1);

    // Expert-Only: Curation Backlog & Pending Confirmations
    queueExpertBox_ = new QGroupBox(tr("Expert · Curation Backlog && Pending Confirmations (romy-learn)"), tiersSplitter);
    auto *qLayout = new QVBoxLayout(queueExpertBox_);
    queueTable_ = new QTableWidget(queueExpertBox_);
    setupTable(queueTable_, {tr("Job ID"), tr("Status"), tr("Session"), tr("Worker Model"), tr("Summary")});
    qLayout->addWidget(queueTable_, 1);

    auto *qActions = new QHBoxLayout();
    approveQueueBtn_ = new QPushButton(tr("Approve Selected"), queueExpertBox_);
    approveQueueBtn_->setObjectName(QStringLiteral("primaryBtn"));
    dismissQueueBtn_ = new QPushButton(tr("Dismiss Selected"), queueExpertBox_);
    connect(approveQueueBtn_, &QPushButton::clicked, this, [this]() { reviewSelectedQueue(QStringLiteral("approve")); });
    connect(dismissQueueBtn_, &QPushButton::clicked, this, [this]() { reviewSelectedQueue(QStringLiteral("dismiss")); });
    qActions->addWidget(approveQueueBtn_);
    qActions->addWidget(dismissQueueBtn_);
    qActions->addStretch(1);
    qLayout->addLayout(qActions);

    tiersSplitter->addWidget(recBox);
    tiersSplitter->addWidget(layersExpertBox_);
    tiersSplitter->addWidget(queueExpertBox_);
    tiersSplitter->setStretchFactor(0, 2);
    tiersSplitter->setStretchFactor(1, 2);
    tiersSplitter->setStretchFactor(2, 1);
    tiersSplitter->setSizes({260, 200, 160});
    layout->addWidget(tiersSplitter, 1);
    return container;
}

void MemoryPage::setExpertMode(bool enabled)
{
    expertMode_ = enabled;
    if (layersExpertBox_) layersExpertBox_->setVisible(enabled);
    if (queueExpertBox_) queueExpertBox_->setVisible(enabled);
    if (lifecycleBtn_) lifecycleBtn_->setVisible(enabled);
    if (promoteRecordBtn_) promoteRecordBtn_->setVisible(enabled);
    if (demoteRecordBtn_) demoteRecordBtn_->setVisible(enabled);
}

void MemoryPage::refresh()
{
    if (!api_) {
        return;
    }
    api_->getJson(QStringLiteral("memory/status"));
    api_->getJson(QStringLiteral("knowledge/collections"));

    QUrlQuery docQ;
    docQ.addQueryItem(QStringLiteral("limit"), QStringLiteral("150"));
    if (!activeCollectionSlug_.isEmpty()) {
        docQ.addQueryItem(QStringLiteral("collection"), activeCollectionSlug_);
    }
    api_->getJson(QStringLiteral("knowledge/documents"), docQ);

    QUrlQuery q;
    q.addQueryItem(QStringLiteral("limit"), QStringLiteral("80"));
    if (searchEdit_ && !searchEdit_->text().trimmed().isEmpty()) {
        q.addQueryItem(QStringLiteral("q"), searchEdit_->text().trimmed());
    }
    if (tierFilterCombo_) {
        const QString tier = tierFilterCombo_->currentData().toString();
        if (!tier.isEmpty() && tier != QStringLiteral("all")) {
            q.addQueryItem(QStringLiteral("tier"), tier);
        }
    }
    api_->getJson(QStringLiteral("memory/records"), q);
    api_->getJson(QStringLiteral("memory/queue"));
}

void MemoryPage::handleResponse(const QString &endpoint, const QJsonObject &response)
{
    if (endpoint == QStringLiteral("memory/status")) {
        populateStatus(response.value(QStringLiteral("memory")).toObject());
    } else if (endpoint == QStringLiteral("knowledge/collections")) {
        if (response.contains(QStringLiteral("collections"))) {
            collections_ = response.value(QStringLiteral("collections")).toArray();
            populateCollections();
        } else if (response.contains(QStringLiteral("collection"))) {
            const QJsonObject col = response.value(QStringLiteral("collection")).toObject();
            activeCollectionSlug_ = col.value(QStringLiteral("name")).toString();
            statusBannerLabel_->setText(
                tr("Saved Knowledge Base \"%1\".").arg(col.value(QStringLiteral("display_name")).toString(activeCollectionSlug_)));
            statusBannerLabel_->setVisible(true);
            refresh();
        }
    } else if (endpoint.startsWith(QStringLiteral("knowledge/collections/"))) {
        statusBannerLabel_->setText(tr("Updated Topic Knowledge Base."));
        statusBannerLabel_->setVisible(true);
        refresh();
    } else if (endpoint == QStringLiteral("knowledge/documents")) {
        kbDocs_ = response.value(QStringLiteral("documents")).toArray();
        populateKnowledge();
    } else if (endpoint.startsWith(QStringLiteral("knowledge/documents/"))) {
        if (!pendingEditDocId_.isEmpty() && response.contains(QStringLiteral("document")) && endpoint == QStringLiteral("knowledge/documents/") + pendingEditDocId_) {
            pendingEditDocId_.clear();
            showDocumentEditorDialog(response.value(QStringLiteral("document")).toObject());
        } else {
            statusBannerLabel_->setText(tr("Updated Knowledge Base document."));
            statusBannerLabel_->setVisible(true);
            refresh();
        }
    } else if (endpoint == QStringLiteral("knowledge/ingest")) {
        const QJsonObject doc = response.value(QStringLiteral("document")).toObject();
        const bool changed = response.value(QStringLiteral("changed")).toBool(true);
        statusBannerLabel_->setText(
            changed
                ? tr("Saved \"%1\" (v%2) into topic \"%3\".")
                      .arg(doc.value(QStringLiteral("title")).toString())
                      .arg(doc.value(QStringLiteral("current_version")).toInt(1))
                      .arg(doc.value(QStringLiteral("collection")).toString())
                : tr("\"%1\" is already unchanged in topic \"%2\".")
                      .arg(doc.value(QStringLiteral("title")).toString(),
                           doc.value(QStringLiteral("collection")).toString()));
        statusBannerLabel_->setVisible(true);
        refresh();
    } else if (endpoint == QStringLiteral("knowledge/ingest/folder")) {
        const QJsonObject rep = response.value(QStringLiteral("report")).toObject();
        statusBannerLabel_->setText(
            tr("Folder import into \"%1\": +%2 added, %3 updated, %4 unchanged, %5 skipped.")
                .arg(rep.value(QStringLiteral("collection")).toString())
                .arg(rep.value(QStringLiteral("added")).toInt())
                .arg(rep.value(QStringLiteral("updated")).toInt())
                .arg(rep.value(QStringLiteral("unchanged")).toInt())
                .arg(rep.value(QStringLiteral("skipped")).toInt()));
        statusBannerLabel_->setVisible(true);
        refresh();
    } else if (endpoint == QStringLiteral("knowledge/search")) {
        const QJsonArray hits = response.value(QStringLiteral("hits")).toArray();
        if (hits.isEmpty()) {
            topicRecallPreview_->setPlainText(tr("No matching excerpts found for this query."));
        } else {
            QStringList lines;
            for (const QJsonValue &v : hits) {
                const QJsonObject h = v.toObject();
                lines << QStringLiteral("[%1] %2\n%3")
                             .arg(h.value(QStringLiteral("citation")).toString(),
                                  h.value(QStringLiteral("title")).toString(),
                                  h.value(QStringLiteral("excerpt")).toString());
            }
            topicRecallPreview_->setPlainText(lines.join(QStringLiteral("\n\n")));
        }
    } else if (endpoint == QStringLiteral("memory/records")) {
        if (response.contains(QStringLiteral("records"))) {
            records_ = response.value(QStringLiteral("records")).toArray();
            populateRecords();
        } else {
            refresh();
        }
    } else if (endpoint.startsWith(QStringLiteral("memory/records/"))) {
        refresh();
    } else if (endpoint == QStringLiteral("memory/queue")) {
        queue_ = response.value(QStringLiteral("queue")).toArray();
        populateQueue();
    } else if (endpoint.startsWith(QStringLiteral("memory/queue/"))) {
        statusBannerLabel_->setText(tr("Updated curation review decision."));
        statusBannerLabel_->setVisible(true);
        refresh();
    } else if (endpoint == QStringLiteral("memory/consolidate")) {
        const QJsonObject rep = response.value(QStringLiteral("report")).toObject();
        statusBannerLabel_->setText(
            tr("Consolidated %1 session(s): +%2 memory record(s), +%3 knowledge item(s), %4 pending review.")
                .arg(rep.value(QStringLiteral("sessions_processed")).toInt())
                .arg(rep.value(QStringLiteral("records_created")).toInt())
                .arg(rep.value(QStringLiteral("knowledge_promoted")).toInt())
                .arg(rep.value(QStringLiteral("pending_review")).toInt()));
        statusBannerLabel_->setVisible(true);
        refresh();
    } else if (endpoint == QStringLiteral("memory/lifecycle/run")) {
        const QJsonObject rep = response.value(QStringLiteral("report")).toObject();
        statusBannerLabel_->setText(
            tr("Tier lifecycle complete: staged %1 in RAM, promoted %2 to SSD, archived %3 to Deep HDD.")
                .arg(rep.value(QStringLiteral("hot_staged")).toInt())
                .arg(rep.value(QStringLiteral("promoted_warm")).toInt())
                .arg(rep.value(QStringLiteral("demoted_deep")).toInt()));
        statusBannerLabel_->setVisible(true);
        refresh();
    }
}

void MemoryPage::handleFailure(const QString &endpoint, const QString &message)
{
    if (!endpoint.startsWith(QStringLiteral("memory/")) && !endpoint.startsWith(QStringLiteral("knowledge/"))) {
        return;
    }
    statusBannerLabel_->setText(tr("Memory/Knowledge error (%1): %2").arg(endpoint, message));
    statusBannerLabel_->setVisible(true);
}

void MemoryPage::populateStatus(const QJsonObject &memoryObj)
{
    const QJsonArray layers = memoryObj.value(QStringLiteral("layers")).toArray();
    layersTable_->setRowCount(layers.size());

    for (int i = 0; i < layers.size(); ++i) {
        const QJsonObject l = layers.at(i).toObject();
        const QString id = l.value(QStringLiteral("id")).toString();
        const int count = l.value(QStringLiteral("record_count")).toInt();
        const double used = l.value(QStringLiteral("used_bytes")).toDouble();
        const double maxB = l.value(QStringLiteral("max_bytes")).toDouble();
        const bool active = l.value(QStringLiteral("active")).toBool();
        const bool isTmpfs = l.value(QStringLiteral("is_tmpfs")).toBool();
        const QString note = l.value(QStringLiteral("note")).toString();
        const QString path = l.value(QStringLiteral("path")).toString();

        if (id == QStringLiteral("hot")) {
            ramCardLabel_->setText(
                tr("%1 active · %2 / %3\n%4")
                    .arg(count)
                    .arg(fmtBytes(used))
                    .arg(fmtBytes(maxB))
                    .arg(isTmpfs ? tr("Volatile tmpfs active (zero SSD wear)") : tr("In-RAM cache active")));
        } else if (id == QStringLiteral("warm")) {
            warmCardLabel_->setText(
                tr("%1 items (%2 visual)\n%3 used on SSD")
                    .arg(count)
                    .arg(memoryObj.value(QStringLiteral("media_records")).toInt())
                    .arg(fmtBytes(used)));
        } else if (id == QStringLiteral("knowledge")) {
            kbCardLabel_->setText(
                tr("%1 topic(s) · %2 doc(s)\n%3 indexed")
                    .arg(collections_.size())
                    .arg(count)
                    .arg(fmtBytes(used)));
        } else if (id == QStringLiteral("deep")) {
            deepCardLabel_->setText(
                active
                    ? tr("%1 archived item(s)\nAuto-promotes when reused").arg(count)
                    : tr("Optional (not configured)\nAdd an archive drive in Storage"));
        }

        const QString sizeCol = maxB > 0.0
            ? QStringLiteral("%1 / %2").arg(fmtBytes(used), fmtBytes(maxB))
            : fmtBytes(used);
        layersTable_->setItem(i, 0, makeCell(QStringLiteral("L%1 · %2").arg(l.value(QStringLiteral("layer")).toInt()).arg(l.value(QStringLiteral("name")).toString())));
        layersTable_->setItem(i, 1, makeCell(l.value(QStringLiteral("medium")).toString()));
        layersTable_->setItem(i, 2, makeCell(active ? tr("Active") : tr("Inactive")));
        layersTable_->setItem(i, 3, makeCell(QString::number(count)));
        layersTable_->setItem(i, 4, makeCell(sizeCol));
        layersTable_->setItem(i, 5, makeCell(path.isEmpty() ? note : QStringLiteral("%1 — %2").arg(path, note)));
    }
    layersTable_->resizeColumnsToContents();
}

void MemoryPage::populateCollections()
{
    const QSignalBlocker blocker(collectionsTable_);
    collectionsTable_->setRowCount(collections_.size() + 1);

    // Row 0: All Knowledge Bases overview
    auto *allItem = makeCell(tr("All Knowledge Bases"));
    allItem->setData(Qt::UserRole, QString());
    collectionsTable_->setItem(0, 0, allItem);
    collectionsTable_->setItem(0, 1, makeCell(tr("All Active")));
    int totalDocs = 0;
    for (const QJsonValue &v : collections_) {
        totalDocs += v.toObject().value(QStringLiteral("document_count")).toInt();
    }
    collectionsTable_->setItem(0, 2, makeCell(QString::number(totalDocs)));

    int selectRow = 0;
    for (int i = 0; i < collections_.size(); ++i) {
        const QJsonObject c = collections_.at(i).toObject();
        const QString slug = c.value(QStringLiteral("name")).toString();
        const QString display = c.value(QStringLiteral("display_name")).toString(slug);
        const bool enabled = c.value(QStringLiteral("enabled")).toBool(true);
        const int docs = c.value(QStringLiteral("document_count")).toInt();

        const int row = i + 1;
        auto *nameCell = makeCell(display);
        nameCell->setData(Qt::UserRole, slug);
        auto *stateCell = makeCell(enabled ? tr("Active") : tr("Paused"));
        stateCell->setForeground(QBrush(QColor(enabled ? QStringLiteral("#34d399") : QStringLiteral("#fb923c"))));

        collectionsTable_->setItem(row, 0, nameCell);
        collectionsTable_->setItem(row, 1, stateCell);
        collectionsTable_->setItem(row, 2, makeCell(QString::number(docs)));

        if (!activeCollectionSlug_.isEmpty() && slug == activeCollectionSlug_) {
            selectRow = row;
        }
    }
    collectionsTable_->selectRow(selectRow);
    // Refresh topic header/buttons without firing another network round-trip.
    const QJsonObject sel = selectedCollectionObj();
    const bool hasTopic = !sel.isEmpty();
    editCollectionBtn_->setEnabled(hasTopic);
    toggleCollectionBtn_->setEnabled(hasTopic);
    deleteCollectionBtn_->setEnabled(hasTopic);
    if (hasTopic) {
        const bool enabled = sel.value(QStringLiteral("enabled")).toBool(true);
        topicHeaderLabel_->setText(sel.value(QStringLiteral("display_name")).toString(sel.value(QStringLiteral("name")).toString()));
        const QString desc = sel.value(QStringLiteral("description")).toString();
        const QString tags = joinTags(sel.value(QStringLiteral("tags")).toArray());
        QString meta = enabled ? tr("Active in Romy chat recall") : tr("Paused (excluded from automatic chat recall)");
        if (!tags.isEmpty()) meta += tr(" · Tags: %1").arg(tags);
        if (!desc.isEmpty()) meta += QStringLiteral("\n") + desc;
        topicMetaLabel_->setText(meta);
        toggleCollectionBtn_->setText(enabled ? tr("Pause") : tr("Activate"));
    } else {
        topicHeaderLabel_->setText(tr("All Knowledge Bases"));
        topicMetaLabel_->setText(
            tr("Select a Topic Knowledge Base on the left—or click \"+ New Knowledge Base…\"—to curate notes, files, folders, and visual references on a specific topic."));
        toggleCollectionBtn_->setText(tr("Pause / Activate"));
    }
}

void MemoryPage::refreshSelectedCollectionDocs()
{
    activeCollectionSlug_ = selectedCollectionSlug();
    const QJsonObject sel = selectedCollectionObj();
    const bool hasTopic = !sel.isEmpty();
    editCollectionBtn_->setEnabled(hasTopic);
    toggleCollectionBtn_->setEnabled(hasTopic);
    deleteCollectionBtn_->setEnabled(hasTopic);
    if (hasTopic) {
        const bool enabled = sel.value(QStringLiteral("enabled")).toBool(true);
        topicHeaderLabel_->setText(sel.value(QStringLiteral("display_name")).toString(sel.value(QStringLiteral("name")).toString()));
        const QString desc = sel.value(QStringLiteral("description")).toString();
        const QString tags = joinTags(sel.value(QStringLiteral("tags")).toArray());
        QString meta = enabled ? tr("Active in Romy chat recall") : tr("Paused (excluded from automatic chat recall)");
        if (!tags.isEmpty()) meta += tr(" · Tags: %1").arg(tags);
        if (!desc.isEmpty()) meta += QStringLiteral("\n") + desc;
        topicMetaLabel_->setText(meta);
        toggleCollectionBtn_->setText(enabled ? tr("Pause") : tr("Activate"));
    } else {
        topicHeaderLabel_->setText(tr("All Knowledge Bases"));
        topicMetaLabel_->setText(
            tr("Showing documents across all Knowledge Bases. Select or create a Topic Knowledge Base on the left to curate a focused set."));
        toggleCollectionBtn_->setText(tr("Pause / Activate"));
    }

    if (api_) {
        QUrlQuery q;
        q.addQueryItem(QStringLiteral("limit"), QStringLiteral("150"));
        if (!activeCollectionSlug_.isEmpty()) {
            q.addQueryItem(QStringLiteral("collection"), activeCollectionSlug_);
        }
        api_->getJson(QStringLiteral("knowledge/documents"), q);
    }
}

QJsonObject MemoryPage::selectedCollectionObj() const
{
    const QString slug = selectedCollectionSlug();
    if (slug.isEmpty()) {
        return {};
    }
    for (const QJsonValue &v : collections_) {
        const QJsonObject c = v.toObject();
        if (c.value(QStringLiteral("name")).toString() == slug) {
            return c;
        }
    }
    return {};
}

QString MemoryPage::selectedCollectionSlug() const
{
    if (!collectionsTable_ || collectionsTable_->currentRow() < 0) {
        return {};
    }
    if (auto *item = collectionsTable_->item(collectionsTable_->currentRow(), 0)) {
        return item->data(Qt::UserRole).toString();
    }
    return {};
}

QString MemoryPage::selectedDocId() const
{
    if (!kbTable_ || kbTable_->currentRow() < 0) {
        return {};
    }
    if (auto *item = kbTable_->item(kbTable_->currentRow(), 0)) {
        return item->data(Qt::UserRole).toString();
    }
    return {};
}

void MemoryPage::populateKnowledge()
{
    kbTable_->setRowCount(kbDocs_.size());
    for (int i = 0; i < kbDocs_.size(); ++i) {
        const QJsonObject d = kbDocs_.at(i).toObject();
        auto *titleCell = makeCell(d.value(QStringLiteral("title")).toString());
        titleCell->setData(Qt::UserRole, d.value(QStringLiteral("id")).toString());
        kbTable_->setItem(i, 0, titleCell);
        kbTable_->setItem(i, 1, makeCell(d.value(QStringLiteral("collection")).toString()));
        kbTable_->setItem(i, 2, makeCell(QStringLiteral("v%1").arg(d.value(QStringLiteral("current_version")).toInt(1))));
        kbTable_->setItem(i, 3, makeCell(d.value(QStringLiteral("source_type")).toString()));
        kbTable_->setItem(i, 4, makeCell(d.value(QStringLiteral("excerpt")).toString()));
    }
    editDocBtn_->setEnabled(!selectedDocId().isEmpty());
    deleteDocBtn_->setEnabled(!selectedDocId().isEmpty());
}

void MemoryPage::openCreateOrEditCollectionDialog(bool editing)
{
    const QJsonObject existing = editing ? selectedCollectionObj() : QJsonObject{};
    if (editing && existing.isEmpty()) {
        return;
    }

    QDialog dlg(this);
    dlg.setWindowTitle(editing ? tr("Edit Topic Knowledge Base") : tr("Create Topic Knowledge Base"));
    dlg.resize(480, 290);

    auto *v = new QVBoxLayout(&dlg);
    auto *form = new QFormLayout();

    auto *nameEdit = new QLineEdit(&dlg);
    nameEdit->setPlaceholderText(tr("e.g. Gentoo Kernel Tuning, 3D Printing, Novel Research"));
    auto *descEdit = new QPlainTextEdit(&dlg);
    descEdit->setPlaceholderText(tr("Describe what belongs in this Knowledge Base and how Romy should use it…"));
    descEdit->setMaximumHeight(90);
    auto *tagsEdit = new QLineEdit(&dlg);
    tagsEdit->setPlaceholderText(tr("Comma-separated topic tags (e.g. gentoo, linux, kernel)"));
    auto *enabledCheck = new QCheckBox(tr("Active in Romy's automatic chat recall"), &dlg);
    enabledCheck->setChecked(true);

    if (editing) {
        nameEdit->setText(existing.value(QStringLiteral("display_name")).toString(existing.value(QStringLiteral("name")).toString()));
        descEdit->setPlainText(existing.value(QStringLiteral("description")).toString());
        tagsEdit->setText(joinTags(existing.value(QStringLiteral("tags")).toArray()));
        enabledCheck->setChecked(existing.value(QStringLiteral("enabled")).toBool(true));
    }

    form->addRow(tr("Topic Name"), nameEdit);
    form->addRow(tr("Description"), descEdit);
    form->addRow(tr("Tags"), tagsEdit);
    form->addRow(QString(), enabledCheck);
    v->addLayout(form, 1);

    auto *btns = new QDialogButtonBox(QDialogButtonBox::Save | QDialogButtonBox::Cancel, &dlg);
    connect(btns, &QDialogButtonBox::accepted, &dlg, &QDialog::accept);
    connect(btns, &QDialogButtonBox::rejected, &dlg, &QDialog::reject);
    v->addWidget(btns);

    if (dlg.exec() != QDialog::Accepted) {
        return;
    }
    const QString displayName = nameEdit->text().trimmed();
    if (displayName.isEmpty()) {
        QMessageBox::information(this, tr("Topic Knowledge Base"), tr("Please enter a topic name."));
        return;
    }
    QJsonObject payload;
    payload.insert(QStringLiteral("name"), editing ? existing.value(QStringLiteral("name")).toString() : displayName);
    payload.insert(QStringLiteral("display_name"), displayName);
    payload.insert(QStringLiteral("description"), descEdit->toPlainText().trimmed());
    payload.insert(QStringLiteral("tags"), splitTags(tagsEdit->text()));
    payload.insert(QStringLiteral("enabled"), enabledCheck->isChecked());

    if (editing) {
        api_->patchJson(QStringLiteral("knowledge/collections/") + existing.value(QStringLiteral("name")).toString(), payload);
    } else {
        api_->postJson(QStringLiteral("knowledge/collections"), payload);
    }
}

void MemoryPage::toggleSelectedCollectionEnabled()
{
    const QJsonObject c = selectedCollectionObj();
    if (c.isEmpty() || !api_) {
        return;
    }
    const QString slug = c.value(QStringLiteral("name")).toString();
    const bool next = !c.value(QStringLiteral("enabled")).toBool(true);
    QJsonObject payload;
    payload.insert(QStringLiteral("enabled"), next);
    api_->patchJson(QStringLiteral("knowledge/collections/") + slug, payload);
}

void MemoryPage::deleteSelectedCollection()
{
    const QJsonObject c = selectedCollectionObj();
    if (c.isEmpty() || !api_) {
        return;
    }
    const QString slug = c.value(QStringLiteral("name")).toString();
    const QString display = c.value(QStringLiteral("display_name")).toString(slug);
    const auto ans = QMessageBox::question(
        this,
        tr("Delete Knowledge Base"),
        tr("Delete Topic Knowledge Base \"%1\" and all %2 document(s) inside it?\n\nOriginal files on your disk are never touched.")
            .arg(display)
            .arg(c.value(QStringLiteral("document_count")).toInt()),
        QMessageBox::Yes | QMessageBox::Cancel,
        QMessageBox::Cancel);
    if (ans != QMessageBox::Yes) {
        return;
    }
    activeCollectionSlug_.clear();
    api_->deleteJson(QStringLiteral("knowledge/collections/") + slug);
}

void MemoryPage::openAddKnowledgeDialog()
{
    QDialog dlg(this);
    dlg.setWindowTitle(tr("Add Knowledge Note"));
    dlg.resize(560, 400);

    auto *v = new QVBoxLayout(&dlg);
    auto *form = new QFormLayout();
    auto *titleEdit = new QLineEdit(&dlg);
    titleEdit->setPlaceholderText(tr("e.g. Project Guidelines, Recipe, Troubleshooting Steps"));
    auto *colCombo = new QComboBox(&dlg);
    colCombo->setEditable(true);
    for (const QJsonValue &val : collections_) {
        const QJsonObject c = val.toObject();
        colCombo->addItem(c.value(QStringLiteral("display_name")).toString(c.value(QStringLiteral("name")).toString()),
                          c.value(QStringLiteral("name")).toString());
    }
    if (!activeCollectionSlug_.isEmpty()) {
        const int idx = colCombo->findData(activeCollectionSlug_);
        if (idx >= 0) colCombo->setCurrentIndex(idx);
        else colCombo->setEditText(activeCollectionSlug_);
    } else if (colCombo->count() == 0) {
        colCombo->setEditText(QStringLiteral("general"));
    }

    auto *tagsEdit = new QLineEdit(&dlg);
    tagsEdit->setPlaceholderText(tr("Optional tags (comma-separated)"));
    auto *contentEdit = new QPlainTextEdit(&dlg);
    contentEdit->setPlaceholderText(tr("Enter notes, guidelines, or reference excerpts for Romy to index and recall…"));

    form->addRow(tr("Title"), titleEdit);
    form->addRow(tr("Topic KB"), colCombo);
    form->addRow(tr("Tags"), tagsEdit);
    form->addRow(tr("Content"), contentEdit);
    v->addLayout(form, 1);

    auto *btns = new QDialogButtonBox(QDialogButtonBox::Save | QDialogButtonBox::Cancel, &dlg);
    connect(btns, &QDialogButtonBox::accepted, &dlg, &QDialog::accept);
    connect(btns, &QDialogButtonBox::rejected, &dlg, &QDialog::reject);
    v->addWidget(btns);

    if (dlg.exec() != QDialog::Accepted) {
        return;
    }
    const QString content = contentEdit->toPlainText().trimmed();
    if (content.isEmpty()) {
        QMessageBox::information(this, tr("Add Knowledge"), tr("Please enter some content to save."));
        return;
    }
    QString targetCol = colCombo->currentData().toString();
    if (targetCol.isEmpty()) {
        targetCol = colCombo->currentText().trimmed();
    }
    if (targetCol.isEmpty()) {
        targetCol = QStringLiteral("general");
    }

    QJsonObject payload;
    payload.insert(QStringLiteral("title"), titleEdit->text().trimmed());
    payload.insert(QStringLiteral("collection"), targetCol);
    payload.insert(QStringLiteral("tags"), splitTags(tagsEdit->text()));
    payload.insert(QStringLiteral("content"), content);
    api_->postJson(QStringLiteral("knowledge/ingest"), payload);
}

void MemoryPage::importFilesToKnowledge()
{
    if (!api_) {
        return;
    }
    const QStringList paths = QFileDialog::getOpenFileNames(
        this,
        tr("Import Text, Markdown, or Code Files into Knowledge Base"),
        QString(),
        tr("Text & Docs (*.md *.txt *.rst *.conf *.json *.yaml *.yml *.toml *.csv *.log *.go *.py *.cpp *.h *.js *.ts *.html *.css *.sh *.ebuild);;All Files (*)"));
    if (paths.isEmpty()) {
        return;
    }
    const QString col = activeCollectionSlug_.isEmpty() ? QStringLiteral("imported") : activeCollectionSlug_;
    for (const QString &p : paths) {
        QJsonObject payload;
        payload.insert(QStringLiteral("collection"), col);
        payload.insert(QStringLiteral("file_path"), p);
        api_->postJson(QStringLiteral("knowledge/ingest"), payload);
    }
}

void MemoryPage::importFolderToKnowledge()
{
    if (!api_) {
        return;
    }
    const QString dir = QFileDialog::getExistingDirectory(
        this,
        tr("Select Folder of Documents to Import into Topic Knowledge Base"));
    if (dir.isEmpty()) {
        return;
    }
    const QString col = activeCollectionSlug_.isEmpty() ? QFileInfo(dir).fileName() : activeCollectionSlug_;
    QJsonObject payload;
    payload.insert(QStringLiteral("collection"), col);
    payload.insert(QStringLiteral("folder_path"), dir);
    payload.insert(QStringLiteral("recursive"), true);
    statusBannerLabel_->setText(tr("Importing folder \"%1\" into topic \"%2\"…").arg(dir, col));
    statusBannerLabel_->setVisible(true);
    api_->postJson(QStringLiteral("knowledge/ingest/folder"), payload);
}

void MemoryPage::addVisualReferenceToKnowledge()
{
    if (!api_) {
        return;
    }
    const QString path = QFileDialog::getOpenFileName(
        this,
        tr("Add Visual Reference Image to Topic Knowledge Base"),
        QString(),
        tr("Images (*.png *.jpg *.jpeg *.webp *.gif)"));
    if (path.isEmpty()) {
        return;
    }
    QFile f(path);
    if (!f.open(QIODevice::ReadOnly)) {
        QMessageBox::warning(this, tr("Visual Reference"), tr("Could not open image file."));
        return;
    }
    const QByteArray raw = f.readAll();
    if (raw.size() > 14 * 1024 * 1024) {
        QMessageBox::warning(this, tr("Visual Reference"), tr("Image exceeds 14 MiB upload limit."));
        return;
    }

    QDialog dlg(this);
    dlg.setWindowTitle(tr("Describe Visual Reference"));
    dlg.resize(460, 240);
    auto *v = new QVBoxLayout(&dlg);
    auto *form = new QFormLayout();
    auto *titleEdit = new QLineEdit(QFileInfo(path).completeBaseName(), &dlg);
    auto *captionEdit = new QPlainTextEdit(&dlg);
    captionEdit->setPlaceholderText(tr("Describe what this reference image shows and how Romy should use it…"));
    form->addRow(tr("Title"), titleEdit);
    form->addRow(tr("Description"), captionEdit);
    v->addLayout(form, 1);
    auto *btns = new QDialogButtonBox(QDialogButtonBox::Save | QDialogButtonBox::Cancel, &dlg);
    connect(btns, &QDialogButtonBox::accepted, &dlg, &QDialog::accept);
    connect(btns, &QDialogButtonBox::rejected, &dlg, &QDialog::reject);
    v->addWidget(btns);

    if (dlg.exec() != QDialog::Accepted) {
        return;
    }
    const QString topic = activeCollectionSlug_.isEmpty() ? QStringLiteral("general") : activeCollectionSlug_;
    const QString title = titleEdit->text().trimmed().isEmpty() ? QFileInfo(path).fileName() : titleEdit->text().trimmed();
    const QString desc = captionEdit->toPlainText().trimmed().isEmpty()
        ? tr("Visual reference image for topic %1 (%2)").arg(topic, QFileInfo(path).fileName())
        : captionEdit->toPlainText().trimmed();

    // 1. Preserve visual asset (WebP + original) in Memory store linked to this topic tag.
    QJsonObject memPayload;
    memPayload.insert(QStringLiteral("kind"), QStringLiteral("media"));
    memPayload.insert(QStringLiteral("modality"), QStringLiteral("image"));
    memPayload.insert(QStringLiteral("title"), title);
    memPayload.insert(QStringLiteral("content"), desc);
    memPayload.insert(QStringLiteral("tags"), QJsonArray{topic, QStringLiteral("visual-reference")});
    memPayload.insert(QStringLiteral("media_filename"), QFileInfo(path).fileName());
    memPayload.insert(QStringLiteral("media_base64"), QString::fromLatin1(raw.toBase64()));
    memPayload.insert(QStringLiteral("stage_hot"), true);
    api_->postJson(QStringLiteral("memory/records"), memPayload);

    // 2. Index reference entry into the Topic Knowledge Base so topic search surfaces it too.
    QJsonObject kbPayload;
    kbPayload.insert(QStringLiteral("collection"), topic);
    kbPayload.insert(QStringLiteral("title"), tr("[Visual] %1").arg(title));
    kbPayload.insert(QStringLiteral("content"), desc + QStringLiteral("\n\nSource image: ") + path);
    kbPayload.insert(QStringLiteral("source_type"), QStringLiteral("media_meta"));
    kbPayload.insert(QStringLiteral("source_ref"), path);
    kbPayload.insert(QStringLiteral("tags"), QJsonArray{topic, QStringLiteral("visual-reference")});
    api_->postJson(QStringLiteral("knowledge/ingest"), kbPayload);
}

void MemoryPage::openEditSelectedDocument()
{
    const QString id = selectedDocId();
    if (id.isEmpty() || !api_) {
        return;
    }
    pendingEditDocId_ = id;
    api_->getJson(QStringLiteral("knowledge/documents/") + id);
}

void MemoryPage::showDocumentEditorDialog(const QJsonObject &doc)
{
    QDialog dlg(this);
    dlg.setWindowTitle(tr("Edit Knowledge Document — %1 (v%2)")
                           .arg(doc.value(QStringLiteral("title")).toString())
                           .arg(doc.value(QStringLiteral("current_version")).toInt(1)));
    dlg.resize(680, 520);

    auto *v = new QVBoxLayout(&dlg);
    auto *form = new QFormLayout();

    auto *titleEdit = new QLineEdit(doc.value(QStringLiteral("title")).toString(), &dlg);
    auto *colCombo = new QComboBox(&dlg);
    colCombo->setEditable(true);
    for (const QJsonValue &val : collections_) {
        const QJsonObject c = val.toObject();
        colCombo->addItem(c.value(QStringLiteral("display_name")).toString(c.value(QStringLiteral("name")).toString()),
                          c.value(QStringLiteral("name")).toString());
    }
    const QString curCol = doc.value(QStringLiteral("collection")).toString();
    const int cIdx = colCombo->findData(curCol);
    if (cIdx >= 0) colCombo->setCurrentIndex(cIdx);
    else colCombo->setEditText(curCol);

    auto *tagsEdit = new QLineEdit(joinTags(doc.value(QStringLiteral("tags")).toArray()), &dlg);
    auto *noteEdit = new QLineEdit(&dlg);
    noteEdit->setPlaceholderText(tr("Optional change note (edits create a new immutable version without erasing history)"));

    QString latestContent;
    const QJsonArray versions = doc.value(QStringLiteral("versions")).toArray();
    if (!versions.isEmpty()) {
        latestContent = versions.last().toObject().value(QStringLiteral("content")).toString();
    }
    auto *contentEdit = new QPlainTextEdit(latestContent, &dlg);

    form->addRow(tr("Title"), titleEdit);
    form->addRow(tr("Topic KB"), colCombo);
    form->addRow(tr("Tags"), tagsEdit);
    form->addRow(tr("Change Note"), noteEdit);
    form->addRow(tr("Content"), contentEdit);
    v->addLayout(form, 1);

    auto *verLbl = new QLabel(
        tr("Immutable version history: %1 version(s) preserved · Source: %2")
            .arg(versions.size())
            .arg(doc.value(QStringLiteral("source_ref")).toString(doc.value(QStringLiteral("source_type")).toString())),
        &dlg);
    verLbl->setWordWrap(true);
    v->addWidget(verLbl);

    auto *btns = new QDialogButtonBox(QDialogButtonBox::Save | QDialogButtonBox::Cancel, &dlg);
    connect(btns, &QDialogButtonBox::accepted, &dlg, &QDialog::accept);
    connect(btns, &QDialogButtonBox::rejected, &dlg, &QDialog::reject);
    v->addWidget(btns);

    if (dlg.exec() != QDialog::Accepted) {
        return;
    }
    QString nextCol = colCombo->currentData().toString();
    if (nextCol.isEmpty()) nextCol = colCombo->currentText().trimmed();
    QJsonObject payload;
    payload.insert(QStringLiteral("title"), titleEdit->text().trimmed());
    payload.insert(QStringLiteral("collection"), nextCol);
    payload.insert(QStringLiteral("tags"), splitTags(tagsEdit->text()));
    payload.insert(QStringLiteral("content"), contentEdit->toPlainText());
    payload.insert(QStringLiteral("change_note"), noteEdit->text().trimmed());
    api_->patchJson(QStringLiteral("knowledge/documents/") + doc.value(QStringLiteral("id")).toString(), payload);
}

void MemoryPage::deleteSelectedDocument()
{
    const QString id = selectedDocId();
    if (id.isEmpty() || !api_) {
        return;
    }
    const auto ans = QMessageBox::question(
        this,
        tr("Remove Knowledge Document"),
        tr("Remove the selected document from this Knowledge Base?\n\nOriginal files on your filesystem are untouched."),
        QMessageBox::Yes | QMessageBox::Cancel,
        QMessageBox::Cancel);
    if (ans == QMessageBox::Yes) {
        api_->deleteJson(QStringLiteral("knowledge/documents/") + id);
    }
}

void MemoryPage::runTopicRecallPreview()
{
    if (!api_ || !topicSearchEdit_) {
        return;
    }
    const QString query = topicSearchEdit_->text().trimmed();
    if (query.isEmpty()) {
        return;
    }
    QUrlQuery q;
    q.addQueryItem(QStringLiteral("q"), query);
    q.addQueryItem(QStringLiteral("limit"), QStringLiteral("6"));
    if (!activeCollectionSlug_.isEmpty()) {
        q.addQueryItem(QStringLiteral("collection"), activeCollectionSlug_);
    }
    topicRecallPreview_->setPlainText(tr("Searching Knowledge Base…"));
    api_->getJson(QStringLiteral("knowledge/search"), q);
}

void MemoryPage::populateRecords()
{
    recordsTable_->setRowCount(records_.size());
    for (int i = 0; i < records_.size(); ++i) {
        const QJsonObject r = records_.at(i).toObject();
        const QString id = r.value(QStringLiteral("id")).toString();
        auto *titleItem = makeCell(r.value(QStringLiteral("title")).toString());
        titleItem->setData(Qt::UserRole, id);
        titleItem->setData(Qt::UserRole + 1, r.value(QStringLiteral("pinned")).toBool());

        QString tierText = r.value(QStringLiteral("tier")).toString();
        if (r.value(QStringLiteral("hot_cached")).toBool()) {
            tierText += QStringLiteral(" + RAM");
        }
        QString detail = r.value(QStringLiteral("content")).toString();
        if (r.contains(QStringLiteral("media")) && r.value(QStringLiteral("media")).isObject()) {
            const QJsonObject m = r.value(QStringLiteral("media")).toObject();
            detail = QStringLiteral("[%1×%2 %3] %4")
                .arg(m.value(QStringLiteral("width")).toInt())
                .arg(m.value(QStringLiteral("height")).toInt())
                .arg(m.value(QStringLiteral("webp_status")).toString())
                .arg(detail);
        }

        recordsTable_->setItem(i, 0, titleItem);
        recordsTable_->setItem(i, 1, makeCell(r.value(QStringLiteral("kind")).toString()));
        recordsTable_->setItem(i, 2, makeCell(tierText));
        recordsTable_->setItem(i, 3, makeCell(QString::number(r.value(QStringLiteral("reuse_count")).toInt())));
        recordsTable_->setItem(i, 4, makeCell(r.value(QStringLiteral("pinned")).toBool() ? tr("Yes") : tr("No")));
        recordsTable_->setItem(i, 5, makeCell(detail));
    }
    recordsTable_->resizeColumnsToContents();
}

void MemoryPage::populateQueue()
{
    queueTable_->setRowCount(queue_.size());
    for (int i = 0; i < queue_.size(); ++i) {
        const QJsonObject q = queue_.at(i).toObject();
        auto *idItem = makeCell(q.value(QStringLiteral("id")).toString());
        idItem->setData(Qt::UserRole, q.value(QStringLiteral("id")).toString());
        queueTable_->setItem(i, 0, idItem);
        queueTable_->setItem(i, 1, makeCell(q.value(QStringLiteral("status")).toString()));
        queueTable_->setItem(i, 2, makeCell(q.value(QStringLiteral("session_id")).toString()));
        queueTable_->setItem(i, 3, makeCell(q.value(QStringLiteral("model_used")).toString()));
        queueTable_->setItem(i, 4, makeCell(q.value(QStringLiteral("summary")).toString()));
    }
    queueTable_->resizeColumnsToContents();
}

void MemoryPage::triggerConsolidation()
{
    if (api_) {
        api_->postJson(QStringLiteral("memory/consolidate"), {});
    }
}

void MemoryPage::triggerLifecycle()
{
    if (api_) {
        api_->postJson(QStringLiteral("memory/lifecycle/run"), {});
    }
}

QString MemoryPage::selectedRecordId() const
{
    if (!recordsTable_ || recordsTable_->currentRow() < 0) {
        return {};
    }
    if (auto *item = recordsTable_->item(recordsTable_->currentRow(), 0)) {
        return item->data(Qt::UserRole).toString();
    }
    return {};
}

bool MemoryPage::selectedRecordPinned() const
{
    if (!recordsTable_ || recordsTable_->currentRow() < 0) {
        return false;
    }
    if (auto *item = recordsTable_->item(recordsTable_->currentRow(), 0)) {
        return item->data(Qt::UserRole + 1).toBool();
    }
    return false;
}

QString MemoryPage::selectedQueueJobId() const
{
    if (!queueTable_ || queueTable_->currentRow() < 0) {
        return {};
    }
    if (auto *item = queueTable_->item(queueTable_->currentRow(), 0)) {
        return item->data(Qt::UserRole).toString();
    }
    return {};
}

void MemoryPage::togglePinSelectedRecord()
{
    const QString id = selectedRecordId();
    if (id.isEmpty() || !api_) {
        return;
    }
    QJsonObject body;
    body.insert(QStringLiteral("pinned"), !selectedRecordPinned());
    api_->patchJson(QStringLiteral("memory/records/") + id, body);
}

void MemoryPage::promoteSelectedRecord()
{
    const QString id = selectedRecordId();
    if (id.isEmpty() || !api_) {
        return;
    }
    QJsonObject body;
    body.insert(QStringLiteral("target_tier"), QStringLiteral("hot"));
    api_->patchJson(QStringLiteral("memory/records/") + id, body);
}

void MemoryPage::demoteSelectedRecord()
{
    const QString id = selectedRecordId();
    if (id.isEmpty() || !api_) {
        return;
    }
    QJsonObject body;
    body.insert(QStringLiteral("target_tier"), QStringLiteral("deep"));
    api_->patchJson(QStringLiteral("memory/records/") + id, body);
}

void MemoryPage::reviewSelectedQueue(const QString &decision)
{
    const QString id = selectedQueueJobId();
    if (id.isEmpty() || !api_) {
        return;
    }
    QJsonObject body;
    body.insert(QStringLiteral("decision"), decision);
    api_->postJson(QStringLiteral("memory/queue/") + id + QStringLiteral("/review"), body);
}
