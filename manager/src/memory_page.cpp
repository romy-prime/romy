#include "memory_page.h"
#include "core_api_client.h"

#include <QComboBox>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFileDialog>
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
    auto *outer = new QVBoxLayout(this);
    outer->setContentsMargins(0, 0, 0, 0);

    auto *scroll = new QScrollArea(this);
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);

    auto *container = new QWidget(scroll);
    auto *layout = new QVBoxLayout(container);
    layout->setSpacing(12);

    // Header
    auto *headerRow = new QHBoxLayout();
    auto *titleCol = new QVBoxLayout();
    auto *title = new QLabel(tr("Memory & Knowledge"), container);
    title->setObjectName(QStringLiteral("heroTitle"));
    everydaySummaryLabel_ = new QLabel(
        tr("Romy remembers helpful preferences, visual creations, and reference knowledge automatically across fast RAM, persistent SSD, and optional archive storage."),
        container);
    everydaySummaryLabel_->setWordWrap(true);
    titleCol->addWidget(title);
    titleCol->addWidget(everydaySummaryLabel_);
    headerRow->addLayout(titleCol, 1);

    refreshBtn_ = new QPushButton(tr("Refresh"), container);
    connect(refreshBtn_, &QPushButton::clicked, this, &MemoryPage::refresh);
    headerRow->addWidget(refreshBtn_);
    layout->addLayout(headerRow);

    // Everyday Summary Cards (4 clear friendly cards)
    auto *cardsRow = new QHBoxLayout();
    auto makeCard = [&](const QString &heading, QLabel **bodyOut) {
        auto *box = new QGroupBox(heading, container);
        auto *v = new QVBoxLayout(box);
        auto *lbl = new QLabel(tr("Loading…"), box);
        lbl->setWordWrap(true);
        v->addWidget(lbl);
        *bodyOut = lbl;
        cardsRow->addWidget(box, 1);
    };
    makeCard(tr("Fast Working Memory (RAM)"), &ramCardLabel_);
    makeCard(tr("Persistent Memory (SSD)"), &warmCardLabel_);
    makeCard(tr("Knowledge Base"), &kbCardLabel_);
    makeCard(tr("Long-Term Archive"), &deepCardLabel_);
    layout->addLayout(cardsRow);

    // Quick Actions Bar
    auto *actionsRow = new QHBoxLayout();
    addKnowledgeBtn_ = new QPushButton(tr("+ Add Knowledge Note…"), container);
    addKnowledgeBtn_->setObjectName(QStringLiteral("primaryBtn"));
    importFileBtn_ = new QPushButton(tr("Import Text File…"), container);
    consolidateBtn_ = new QPushButton(tr("Consolidate Active Memory"), container);
    lifecycleBtn_ = new QPushButton(tr("Run Tier Lifecycle Pass"), container);
    connect(addKnowledgeBtn_, &QPushButton::clicked, this, &MemoryPage::openAddKnowledgeDialog);
    connect(importFileBtn_, &QPushButton::clicked, this, &MemoryPage::importFileToKnowledge);
    connect(consolidateBtn_, &QPushButton::clicked, this, &MemoryPage::triggerConsolidation);
    connect(lifecycleBtn_, &QPushButton::clicked, this, &MemoryPage::triggerLifecycle);

    actionsRow->addWidget(addKnowledgeBtn_);
    actionsRow->addWidget(importFileBtn_);
    actionsRow->addWidget(consolidateBtn_);
    actionsRow->addWidget(lifecycleBtn_);
    actionsRow->addStretch(1);
    layout->addLayout(actionsRow);

    statusBannerLabel_ = new QLabel(container);
    statusBannerLabel_->setWordWrap(true);
    statusBannerLabel_->setVisible(false);
    layout->addWidget(statusBannerLabel_);

    // Remembered Items & Visual Memories
    auto *recBox = new QGroupBox(tr("Remembered Context & Visual Creations"), container);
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
    recordsTable_->setMinimumHeight(180);
    recLayout->addWidget(recordsTable_);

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
    layout->addWidget(recBox);

    // Knowledge Base Documents
    auto *kbBox = new QGroupBox(tr("Knowledge Base Documents (romy-know)"), container);
    auto *kbLayout = new QVBoxLayout(kbBox);
    kbTable_ = new QTableWidget(kbBox);
    setupTable(kbTable_, {tr("Title"), tr("Collection"), tr("Version"), tr("Source"), tr("Excerpt")});
    kbTable_->setMinimumHeight(140);
    kbLayout->addWidget(kbTable_);
    layout->addWidget(kbBox);

    // Expert-Only: 5-Layer Diagnostics Table
    layersExpertBox_ = new QGroupBox(tr("Expert · 5-Layer Storage & tmpfs Diagnostics"), container);
    auto *layersLayout = new QVBoxLayout(layersExpertBox_);
    layersTable_ = new QTableWidget(layersExpertBox_);
    setupTable(layersTable_, {tr("Layer"), tr("Medium"), tr("State"), tr("Items"), tr("Size / Cap"), tr("Path / Notes")});
    layersTable_->setMinimumHeight(170);
    layersLayout->addWidget(layersTable_);
    layout->addWidget(layersExpertBox_);

    // Expert-Only: Curation Backlog & Pending Confirmations
    queueExpertBox_ = new QGroupBox(tr("Expert · Curation Backlog & Pending Confirmations (romy-learn)"), container);
    auto *qLayout = new QVBoxLayout(queueExpertBox_);
    queueTable_ = new QTableWidget(queueExpertBox_);
    setupTable(queueTable_, {tr("Job ID"), tr("Status"), tr("Session"), tr("Worker Model"), tr("Summary")});
    queueTable_->setMinimumHeight(140);
    qLayout->addWidget(queueTable_);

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
    layout->addWidget(queueExpertBox_);

    layout->addStretch(1);
    scroll->setWidget(container);
    outer->addWidget(scroll);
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
    api_->getJson(QStringLiteral("knowledge/documents"));
    api_->getJson(QStringLiteral("memory/queue"));
}

void MemoryPage::handleResponse(const QString &endpoint, const QJsonObject &response)
{
    if (endpoint == QStringLiteral("memory/status")) {
        populateStatus(response.value(QStringLiteral("memory")).toObject());
    } else if (endpoint == QStringLiteral("memory/records")) {
        if (response.contains(QStringLiteral("records"))) {
            records_ = response.value(QStringLiteral("records")).toArray();
            populateRecords();
        } else {
            refresh();
        }
    } else if (endpoint.startsWith(QStringLiteral("memory/records/"))) {
        refresh();
    } else if (endpoint == QStringLiteral("knowledge/documents")) {
        kbDocs_ = response.value(QStringLiteral("documents")).toArray();
        populateKnowledge();
    } else if (endpoint == QStringLiteral("knowledge/ingest")) {
        const QJsonObject doc = response.value(QStringLiteral("document")).toObject();
        statusBannerLabel_->setText(
            tr("Saved \"%1\" (v%2) into Romy's Knowledge Base.")
                .arg(doc.value(QStringLiteral("title")).toString())
                .arg(doc.value(QStringLiteral("current_version")).toInt(1)));
        statusBannerLabel_->setVisible(true);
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
    statusBannerLabel_->setText(tr("Memory/Knowledge operation error (%1): %2").arg(endpoint, message));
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
                tr("%1 active items · %2 / %3\n%4")
                    .arg(count)
                    .arg(fmtBytes(used))
                    .arg(fmtBytes(maxB))
                    .arg(isTmpfs ? tr("Volatile tmpfs active (zero SSD wear)") : tr("In-RAM cache active")));
        } else if (id == QStringLiteral("warm")) {
            warmCardLabel_->setText(
                tr("%1 persistent items (%2 visual)\n%3 used on SSD")
                    .arg(count)
                    .arg(memoryObj.value(QStringLiteral("media_records")).toInt())
                    .arg(fmtBytes(used)));
        } else if (id == QStringLiteral("knowledge")) {
            kbCardLabel_->setText(
                tr("%1 versioned document(s)\n%2 indexed")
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

void MemoryPage::populateKnowledge()
{
    kbTable_->setRowCount(kbDocs_.size());
    for (int i = 0; i < kbDocs_.size(); ++i) {
        const QJsonObject d = kbDocs_.at(i).toObject();
        kbTable_->setItem(i, 0, makeCell(d.value(QStringLiteral("title")).toString()));
        kbTable_->setItem(i, 1, makeCell(d.value(QStringLiteral("collection")).toString()));
        kbTable_->setItem(i, 2, makeCell(QStringLiteral("v%1").arg(d.value(QStringLiteral("current_version")).toInt(1))));
        kbTable_->setItem(i, 3, makeCell(d.value(QStringLiteral("source_type")).toString()));
        kbTable_->setItem(i, 4, makeCell(d.value(QStringLiteral("excerpt")).toString()));
    }
    kbTable_->resizeColumnsToContents();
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

void MemoryPage::openAddKnowledgeDialog()
{
    QDialog dlg(this);
    dlg.setWindowTitle(tr("Add Knowledge Note"));
    dlg.resize(520, 360);

    auto *v = new QVBoxLayout(&dlg);
    auto *form = new QFormLayout();
    auto *titleEdit = new QLineEdit(&dlg);
    titleEdit->setPlaceholderText(tr("e.g. Project Guidelines or Hardware Spec"));
    auto *colEdit = new QLineEdit(QStringLiteral("general"), &dlg);
    auto *contentEdit = new QPlainTextEdit(&dlg);
    contentEdit->setPlaceholderText(tr("Enter reference text that Romy should index and recall when relevant…"));
    form->addRow(tr("Title"), titleEdit);
    form->addRow(tr("Collection"), colEdit);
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
    QJsonObject payload;
    payload.insert(QStringLiteral("title"), titleEdit->text().trimmed());
    payload.insert(QStringLiteral("collection"), colEdit->text().trimmed().isEmpty() ? QStringLiteral("general") : colEdit->text().trimmed());
    payload.insert(QStringLiteral("content"), content);
    api_->postJson(QStringLiteral("knowledge/ingest"), payload);
}

void MemoryPage::importFileToKnowledge()
{
    const QString path = QFileDialog::getOpenFileName(
        this,
        tr("Import Text or Markdown Document into Romy Knowledge Base"),
        QString(),
        tr("Text & Docs (*.md *.txt *.conf *.json *.yaml *.yml *.csv *.log);;All Files (*)"));
    if (path.isEmpty() || !api_) {
        return;
    }
    QJsonObject payload;
    payload.insert(QStringLiteral("collection"), QStringLiteral("imported"));
    payload.insert(QStringLiteral("file_path"), path);
    api_->postJson(QStringLiteral("knowledge/ingest"), payload);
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
