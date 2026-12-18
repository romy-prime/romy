#include "models_jobs_page.h"

#include <QAbstractItemView>
#include <QBrush>
#include <QCheckBox>
#include <QColor>
#include <QComboBox>
#include <QDialog>
#include <QDialogButtonBox>
#include <QEvent>
#include <QFormLayout>
#include <QHBoxLayout>
#include <QHash>
#include <QHeaderView>
#include <QKeyEvent>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QSignalBlocker>
#include <QTabWidget>
#include <QTableWidget>
#include <QTableWidgetItem>
#include <QTimer>
#include <QVBoxLayout>

#include <algorithm>

namespace {

constexpr int kRoleRowKey = Qt::UserRole;
constexpr int kRoleSortBytes = Qt::UserRole + 10;
constexpr int kRoleJobId = Qt::UserRole;

class SizeTableItem final : public QTableWidgetItem
{
public:
    SizeTableItem(const QString &text, double bytes)
        : QTableWidgetItem(text)
    {
        setFlags(flags() & ~Qt::ItemIsEditable);
        setData(kRoleSortBytes, bytes);
        setTextAlignment(Qt::AlignRight | Qt::AlignVCenter);
    }

    bool operator<(const QTableWidgetItem &other) const override
    {
        const double a = data(kRoleSortBytes).toDouble();
        const double b = other.data(kRoleSortBytes).toDouble();
        if (a != b) {
            return a < b;
        }
        return QTableWidgetItem::operator<(other);
    }
};

QTableWidgetItem *roCell(const QString &text)
{
    auto *item = new QTableWidgetItem(text);
    item->setFlags(item->flags() & ~Qt::ItemIsEditable);
    return item;
}

QString fmtModelBytes(double bytes)
{
    if (bytes <= 0.0) {
        return QStringLiteral("—");
    }
    constexpr double mib = 1024.0 * 1024.0;
    constexpr double gib = 1024.0 * 1024.0 * 1024.0;
    if (bytes < gib) {
        return QStringLiteral("%1 MiB").arg(bytes / mib, 0, 'f', 0);
    }
    return QStringLiteral("%1 GiB").arg(bytes / gib, 0, 'f', 1);
}

QString normalizeStorePath(QString path)
{
    path = path.trimmed();
    while (path.size() > 1 && path.endsWith(QLatin1Char('/'))) {
        path.chop(1);
    }
    return path;
}

QString formatSpec(const QString &paramSize, const QString &quant)
{
    const QString p = paramSize.trimmed();
    const QString q = quant.trimmed();
    if (!p.isEmpty() && !q.isEmpty()) {
        return p + QStringLiteral(" · ") + q;
    }
    if (!p.isEmpty()) {
        return p;
    }
    if (!q.isEmpty()) {
        return q;
    }
    return QStringLiteral("—");
}

QString compactPipeLabel(const QJsonObject &backend, const QJsonObject &meta)
{
    const QString id = backend.value(QStringLiteral("id")).toString();
    const QString computeTag = meta.value(QStringLiteral("compute_tag")).toString().trimmed();
    const QString execTarget = backend.value(QStringLiteral("execution_target")).toString().trimmed();
    const QString display = meta.value(QStringLiteral("display_label")).toString().trimmed();
    const QString name = backend.value(QStringLiteral("name")).toString().trimmed();

    if (!computeTag.isEmpty()) {
        return QStringLiteral("%1 (%2)").arg(computeTag, id);
    }
    if (!display.isEmpty()) {
        return display;
    }
    if (!execTarget.isEmpty() && execTarget.compare(QStringLiteral("auto"), Qt::CaseInsensitive) != 0) {
        return QStringLiteral("%1 (%2)").arg(execTarget.toUpper(), id);
    }
    if (!name.isEmpty() && name != id) {
        return QStringLiteral("%1 (%2)").arg(name, id);
    }
    return id;
}

} // namespace

AggregatedInstalledInventory aggregateInstalledModels(
    const QJsonArray &installedModelBackends,
    const QJsonArray &backendsMeta,
    const QJsonArray &providersMeta,
    bool groupSharedStores)
{
    AggregatedInstalledInventory out;

    QHash<QString, QJsonObject> metaById;
    for (const QJsonValue &v : backendsMeta) {
        const QJsonObject obj = v.toObject();
        const QString id = obj.value(QStringLiteral("id")).toString();
        if (!id.isEmpty()) {
            metaById.insert(id, obj);
        }
    }

    QSet<QString> availableProviders;
    for (const QJsonValue &v : providersMeta) {
        const QJsonObject p = v.toObject();
        if (p.value(QStringLiteral("status")).toString() == QStringLiteral("available")) {
            availableProviders.insert(p.value(QStringLiteral("id")).toString().trimmed().toLower());
        }
    }

    QHash<QString, int> rowIndexByKey;

    for (const QJsonValue &backendVal : installedModelBackends) {
        const QJsonObject entry = backendVal.toObject();
        const QJsonObject backend = entry.value(QStringLiteral("backend")).toObject();
        const QString backendId = backend.value(QStringLiteral("id")).toString().trimmed();
        const QJsonObject meta = metaById.value(backendId);
        const QString backendName = backend.value(QStringLiteral("name")).toString(backendId);
        const QString provider = backend.value(QStringLiteral("provider")).toString().trimmed().toLower();
        const bool enabled = backend.value(QStringLiteral("enabled")).toBool(true);
        const QString error = entry.value(QStringLiteral("error")).toString().trimmed();

        if (!error.isEmpty()) {
            out.errors.append(InstalledInventoryError{backendId, backendName, error});
            continue;
        }

        QString storePath = normalizeStorePath(backend.value(QStringLiteral("storage_path")).toString());
        if (storePath.isEmpty()) {
            storePath = normalizeStorePath(meta.value(QStringLiteral("storage_path")).toString());
        }

        const bool lifecycleAvailable = enabled && availableProviders.contains(provider);
        const QString pipeLabel = compactPipeLabel(backend, meta);
        const QJsonArray models = entry.value(QStringLiteral("models")).toArray();

        for (const QJsonValue &modelVal : models) {
            const QJsonObject model = modelVal.toObject();
            const QString modelId = model.value(QStringLiteral("model")).toString(
                model.value(QStringLiteral("name")).toString()).trimmed();
            if (modelId.isEmpty()) {
                continue;
            }
            const QString displayName = model.value(QStringLiteral("name")).toString(modelId).trimmed();
            const double sizeBytes = model.value(QStringLiteral("size")).toDouble();
            const QString digest = model.value(QStringLiteral("digest")).toString().trimmed().toLower();
            const QJsonObject details = model.value(QStringLiteral("details")).toObject();
            const QString format = details.value(QStringLiteral("format")).toString().trimmed();
            const QString family = details.value(QStringLiteral("family")).toString().trimmed();
            const QString paramSize = details.value(QStringLiteral("parameter_size")).toString().trimmed();
            const QString quant = details.value(QStringLiteral("quantization_level")).toString().trimmed();

            QString key;
            if (groupSharedStores) {
                if (!storePath.isEmpty()) {
                    key = provider + QStringLiteral("|store:") + storePath
                        + QStringLiteral("|model:") + modelId.toLower();
                } else if (!digest.isEmpty()) {
                    key = provider + QStringLiteral("|digest:") + digest
                        + QStringLiteral("|model:") + modelId.toLower();
                } else {
                    key = provider + QStringLiteral("|backend:") + backendId
                        + QStringLiteral("|model:") + modelId.toLower();
                }
            } else {
                key = provider + QStringLiteral("|backend:") + backendId
                    + QStringLiteral("|model:") + modelId.toLower();
            }

            const auto existingIt = rowIndexByKey.constFind(key);
            if (existingIt == rowIndexByKey.constEnd()) {
                InstalledModelRow row;
                row.key = key;
                row.modelId = modelId;
                row.displayName = displayName;
                row.provider = provider;
                row.storePath = storePath;
                row.digest = digest;
                row.format = format;
                row.family = family;
                row.parameterSize = paramSize;
                row.quantization = quant;
                row.sizeBytes = sizeBytes;
                if (lifecycleAvailable) {
                    row.primaryDeleteBackendId = backendId;
                    row.canDelete = true;
                }
                row.consumerBackendIds.append(backendId);
                row.consumerPipeLabels.append(pipeLabel);

                rowIndexByKey.insert(key, out.rows.size());
                out.rows.append(row);
            } else {
                InstalledModelRow &row = out.rows[existingIt.value()];
                if (!row.consumerBackendIds.contains(backendId)) {
                    row.consumerBackendIds.append(backendId);
                    row.consumerPipeLabels.append(pipeLabel);
                }
                if (row.sizeBytes <= 0.0 && sizeBytes > 0.0) {
                    row.sizeBytes = sizeBytes;
                }
                if (row.storePath.isEmpty() && !storePath.isEmpty()) {
                    row.storePath = storePath;
                }
                if (row.digest.isEmpty() && !digest.isEmpty()) {
                    row.digest = digest;
                }
                if (row.format.isEmpty() && !format.isEmpty()) {
                    row.format = format;
                }
                if (row.family.isEmpty() && !family.isEmpty()) {
                    row.family = family;
                }
                if (row.parameterSize.isEmpty() && !paramSize.isEmpty()) {
                    row.parameterSize = paramSize;
                }
                if (row.quantization.isEmpty() && !quant.isEmpty()) {
                    row.quantization = quant;
                }
                if (!row.canDelete && lifecycleAvailable) {
                    row.primaryDeleteBackendId = backendId;
                    row.canDelete = true;
                }
            }
        }
    }

    for (InstalledModelRow &row : out.rows) {
        const QString provLabel = row.provider.isEmpty() ? QStringLiteral("store") : row.provider;
        if (row.consumerBackendIds.size() > 1) {
            row.storeLabel = QStringLiteral("%1 · shared (%2 pipes)")
                                 .arg(provLabel)
                                 .arg(row.consumerBackendIds.size());
        } else if (!row.storePath.isEmpty()) {
            row.storeLabel = provLabel;
        } else {
            row.storeLabel = provLabel + QStringLiteral(" · ") + row.consumerBackendIds.join(QStringLiteral(", "));
        }
        if (row.sizeBytes > 0.0) {
            out.totalBytes += row.sizeBytes;
        }
    }

    std::sort(out.rows.begin(), out.rows.end(), [](const InstalledModelRow &a, const InstalledModelRow &b) {
        const int cmp = QString::compare(a.modelId, b.modelId, Qt::CaseInsensitive);
        if (cmp != 0) {
            return cmp < 0;
        }
        return a.key < b.key;
    });

    return out;
}

bool matchesInstalledModelFilter(
    const InstalledModelRow &row,
    const QString &needleLower,
    const QString &pipeFilterId)
{
    if (!pipeFilterId.isEmpty() && !row.consumerBackendIds.contains(pipeFilterId)) {
        return false;
    }
    if (needleLower.isEmpty()) {
        return true;
    }
    const QString haystack = (
        row.modelId + QLatin1Char(' ')
        + row.displayName + QLatin1Char(' ')
        + row.provider + QLatin1Char(' ')
        + row.family + QLatin1Char(' ')
        + row.parameterSize + QLatin1Char(' ')
        + row.quantization + QLatin1Char(' ')
        + row.format + QLatin1Char(' ')
        + row.storeLabel + QLatin1Char(' ')
        + row.storePath + QLatin1Char(' ')
        + row.consumerBackendIds.join(QLatin1Char(' ')) + QLatin1Char(' ')
        + row.consumerPipeLabels.join(QLatin1Char(' '))
    ).toLower();

    // Support space-separated multi-token matching (e.g. "qwen 32b")
    const QStringList tokens = needleLower.split(QLatin1Char(' '), Qt::SkipEmptyParts);
    for (const QString &tok : tokens) {
        if (!haystack.contains(tok)) {
            return false;
        }
    }
    return true;
}

ModelsJobsPage::ModelsJobsPage(CoreApiClient *api, QWidget *parent)
    : QWidget(parent)
    , api_(api)
{
    auto *layout = new QVBoxLayout(this);
    layout->setContentsMargins(0, 4, 0, 0);
    layout->setSpacing(8);

    tabs_ = new QTabWidget(this);

    // ---- Tab 1: Installed Models ----
    auto *installedPage = new QWidget(tabs_);
    auto *installedLayout = new QVBoxLayout(installedPage);
    installedLayout->setContentsMargins(8, 8, 8, 8);
    installedLayout->setSpacing(8);

    // Compact single-row filter & action toolbar
    auto *toolbar = new QHBoxLayout;
    toolbar->setSpacing(8);

    filterEdit_ = new QLineEdit(installedPage);
    filterEdit_->setClearButtonEnabled(true);
    filterEdit_->setPlaceholderText(tr("Filter models by name, family, quant, store, or pipe…"));

    pipeFilterCombo_ = new QComboBox(installedPage);
    pipeFilterCombo_->setMinimumWidth(160);
    pipeFilterCombo_->addItem(tr("All pipes"), QString());

    groupSharedStoresCheck_ = new QCheckBox(tr("Group shared stores"), installedPage);
    groupSharedStoresCheck_->setChecked(true);
    groupSharedStoresCheck_->setToolTip(
        tr("Combine models stored once on disk across all consumer pipes. Uncheck to inspect per-backend rows."));

    pullModelButton_ = new QPushButton(tr("Pull Model…"), installedPage);
    pullModelButton_->setToolTip(tr("Pull a model by exact identifier through a managed provider backend."));

    refreshInstalledButton_ = new QPushButton(tr("Refresh"), installedPage);

    toolbar->addWidget(filterEdit_, 1);
    toolbar->addWidget(pipeFilterCombo_);
    toolbar->addWidget(groupSharedStoresCheck_);
    toolbar->addWidget(pullModelButton_);
    toolbar->addWidget(refreshInstalledButton_);
    installedLayout->addLayout(toolbar);

    // Inline error banner (hidden unless a backend inventory error occurs)
    inventoryErrorBanner_ = new QLabel(installedPage);
    inventoryErrorBanner_->setObjectName(QStringLiteral("inlineWarning"));
    inventoryErrorBanner_->setWordWrap(true);
    inventoryErrorBanner_->setVisible(false);
    installedLayout->addWidget(inventoryErrorBanner_);

    // Deduplicated, sortable, checkable Installed Models table
    installedTable_ = new QTableWidget(installedPage);
    installedTable_->setColumnCount(6);
    installedTable_->setHorizontalHeaderLabels({
        tr("Model"), tr("Size"), tr("Spec"), tr("Family"), tr("Store"), tr("Consumer Pipes")
    });
    installedTable_->setSelectionBehavior(QAbstractItemView::SelectRows);
    installedTable_->setSelectionMode(QAbstractItemView::ExtendedSelection);
    installedTable_->setEditTriggers(QAbstractItemView::NoEditTriggers);
    installedTable_->setAlternatingRowColors(true);
    installedTable_->verticalHeader()->setVisible(false);
    installedTable_->setSortingEnabled(true);
    installedTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::Stretch);
    installedTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    installedTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    installedTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    installedTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    installedTable_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::Stretch);
    installedTable_->installEventFilter(this);
    installedLayout->addWidget(installedTable_, 1);

    // Bottom summary & bulk actions bar
    auto *bottomBar = new QHBoxLayout;
    bottomBar->setSpacing(8);

    installedSummaryLabel_ = new QLabel(tr("Loading installed models…"), installedPage);
    installedSummaryLabel_->setObjectName(QStringLiteral("pageSubtitle"));

    checkVisibleButton_ = new QPushButton(tr("Check Visible"), installedPage);
    checkVisibleButton_->setToolTip(tr("Check all currently filtered deletable models for bulk removal."));
    checkVisibleButton_->setEnabled(false);

    clearChecksButton_ = new QPushButton(tr("Clear Checks"), installedPage);
    clearChecksButton_->setEnabled(false);

    removeSelectedButton_ = new QPushButton(tr("Remove Selected…"), installedPage);
    removeSelectedButton_->setObjectName(QStringLiteral("dangerBtn"));
    removeSelectedButton_->setEnabled(false);

    bottomBar->addWidget(installedSummaryLabel_, 1);
    bottomBar->addWidget(checkVisibleButton_);
    bottomBar->addWidget(clearChecksButton_);
    bottomBar->addWidget(removeSelectedButton_);
    installedLayout->addLayout(bottomBar);

    tabs_->addTab(installedPage, tr("Installed Models"));

    // ---- Tab 2: Download Jobs ----
    auto *jobsPage = new QWidget(tabs_);
    auto *jobsLayout = new QVBoxLayout(jobsPage);
    jobsLayout->setContentsMargins(8, 8, 8, 8);
    jobsLayout->setSpacing(8);

    jobsTable_ = new QTableWidget(jobsPage);
    jobsTable_->setColumnCount(6);
    jobsTable_->setHorizontalHeaderLabels({
        tr("Model"), tr("Backend"), tr("Status"), tr("Progress"), tr("Transferred"), tr("Message")
    });
    jobsTable_->setSelectionBehavior(QAbstractItemView::SelectRows);
    jobsTable_->setSelectionMode(QAbstractItemView::SingleSelection);
    jobsTable_->setEditTriggers(QAbstractItemView::NoEditTriggers);
    jobsTable_->setAlternatingRowColors(true);
    jobsTable_->verticalHeader()->setVisible(false);
    jobsTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    jobsTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    jobsTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    jobsTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    jobsTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    jobsTable_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::Stretch);
    jobsLayout->addWidget(jobsTable_, 1);

    auto *jobsBar = new QHBoxLayout;
    jobsBar->setSpacing(8);
    jobsSummaryLabel_ = new QLabel(tr("No jobs loaded."), jobsPage);
    jobsSummaryLabel_->setObjectName(QStringLiteral("pageSubtitle"));
    auto *refreshJobsBtn = new QPushButton(tr("Refresh"), jobsPage);
    cancelJobButton_ = new QPushButton(tr("Cancel Download…"), jobsPage);
    cancelJobButton_->setObjectName(QStringLiteral("dangerBtn"));
    cancelJobButton_->setEnabled(false);
    jobsBar->addWidget(jobsSummaryLabel_, 1);
    jobsBar->addWidget(refreshJobsBtn);
    jobsBar->addWidget(cancelJobButton_);
    jobsLayout->addLayout(jobsBar);

    tabs_->addTab(jobsPage, tr("Jobs"));
    tabs_->setTabVisible(0, false);
    tabs_->setCurrentIndex(1);

    layout->addWidget(tabs_, 1);

    // Jobs auto-poll timer (only active while this page is shown)
    jobsPollTimer_ = new QTimer(this);
    jobsPollTimer_->setInterval(2500);
    connect(jobsPollTimer_, &QTimer::timeout, this, &ModelsJobsPage::refreshJobs);

    // Signals
    connect(filterEdit_, &QLineEdit::textChanged, this, [this](const QString &) {
        rebuildInstalledTable();
    });
    connect(pipeFilterCombo_, qOverload<int>(&QComboBox::currentIndexChanged), this, [this](int) {
        rebuildInstalledTable();
    });
    connect(groupSharedStoresCheck_, &QCheckBox::toggled, this, [this](bool) {
        checkedKeys_.clear();
        rebuildInstalledTable();
    });
    connect(refreshInstalledButton_, &QPushButton::clicked, this, &ModelsJobsPage::refreshInstalled);
    connect(pullModelButton_, &QPushButton::clicked, this, &ModelsJobsPage::openPullModelDialog);
    connect(installedTable_, &QTableWidget::itemChanged,
            this, &ModelsJobsPage::handleInstalledItemChanged);
    connect(installedTable_, &QTableWidget::itemSelectionChanged,
            this, &ModelsJobsPage::updateSelectionSummary);
    connect(checkVisibleButton_, &QPushButton::clicked, this, [this]() {
        for (const InstalledModelRow &row : visibleRows_) {
            if (row.canDelete) {
                checkedKeys_.insert(row.key);
            }
        }
        rebuildInstalledTable();
    });
    connect(clearChecksButton_, &QPushButton::clicked, this, [this]() {
        checkedKeys_.clear();
        rebuildInstalledTable();
    });
    connect(removeSelectedButton_, &QPushButton::clicked, this, &ModelsJobsPage::startBulkRemoval);

    connect(refreshJobsBtn, &QPushButton::clicked, this, &ModelsJobsPage::refreshJobs);
    connect(cancelJobButton_, &QPushButton::clicked, this, &ModelsJobsPage::cancelSelectedJob);
    connect(jobsTable_, &QTableWidget::itemSelectionChanged, this, [this]() {
        const int row = jobsTable_->currentRow();
        bool active = false;
        if (row >= 0 && jobsTable_->item(row, 2)) {
            const QString status = jobsTable_->item(row, 2)->text();
            active = status == QStringLiteral("queued")
                || status == QStringLiteral("running")
                || status == QStringLiteral("cancelling");
        }
        cancelJobButton_->setEnabled(active);
    });

    if (api_) {
        connect(api_, &CoreApiClient::requestSucceeded, this, &ModelsJobsPage::handleResponse);
        connect(api_, &CoreApiClient::requestFailed, this, &ModelsJobsPage::handleFailure);
    }
}

void ModelsJobsPage::refresh()
{
    if (!api_) {
        return;
    }
    api_->getJson(QStringLiteral("providers"));
    api_->getJson(QStringLiteral("backends"));
    api_->getJson(QStringLiteral("runtime"));
    refreshInstalled();
    refreshJobs();
}

void ModelsJobsPage::refreshInstalled()
{
    if (!api_ || bulkDeleting_) {
        return;
    }
    installedSummaryLabel_->setText(tr("Refreshing model inventory…"));
    api_->getJson(QStringLiteral("models"));
}

void ModelsJobsPage::refreshJobs()
{
    if (!api_) {
        return;
    }
    api_->getJson(QStringLiteral("jobs"));
}

void ModelsJobsPage::setPollingActive(bool active)
{
    if (!jobsPollTimer_) {
        return;
    }
    if (active) {
        if (!jobsPollTimer_->isActive()) {
            jobsPollTimer_->start();
        }
    } else if (jobsPollTimer_->isActive()) {
        jobsPollTimer_->stop();
    }
}

void ModelsJobsPage::showInstalledTab()
{
    if (tabs_) {
        tabs_->setCurrentIndex(0);
    }
}

void ModelsJobsPage::setModelStorageRoot(const QString &rootPath)
{
    modelStorageRoot_ = rootPath;
}

void ModelsJobsPage::setRuntimeProviders(const QJsonArray &runtimeProviders)
{
    runtimeProviders_ = runtimeProviders;
}

bool ModelsJobsPage::eventFilter(QObject *watched, QEvent *event)
{
    if (watched == installedTable_ && event->type() == QEvent::KeyPress) {
        auto *keyEvent = static_cast<QKeyEvent *>(event);
        if (keyEvent->key() == Qt::Key_Space && !bulkDeleting_) {
            const QModelIndexList selected = installedTable_->selectionModel()->selectedRows();
            if (!selected.isEmpty()) {
                bool anyUnchecked = false;
                for (const QModelIndex &idx : selected) {
                    if (auto *item = installedTable_->item(idx.row(), 0)) {
                        if ((item->flags() & Qt::ItemIsUserCheckable) && item->checkState() != Qt::Checked) {
                            anyUnchecked = true;
                            break;
                        }
                    }
                }
                const Qt::CheckState targetState = anyUnchecked ? Qt::Checked : Qt::Unchecked;
                for (const QModelIndex &idx : selected) {
                    if (auto *item = installedTable_->item(idx.row(), 0)) {
                        if (item->flags() & Qt::ItemIsUserCheckable) {
                            item->setCheckState(targetState);
                        }
                    }
                }
                return true;
            }
        }
    }
    return QWidget::eventFilter(watched, event);
}

void ModelsJobsPage::handleResponse(const QString &endpoint, const QJsonObject &response)
{
    if (endpoint == QStringLiteral("providers")) {
        providers_ = response.value(QStringLiteral("providers")).toArray();
        if (!installedModelBackends_.isEmpty()) {
            rebuildInstalledTable();
        }
        return;
    }

    if (endpoint == QStringLiteral("backends") && response.contains(QStringLiteral("backends"))) {
        backends_ = response.value(QStringLiteral("backends")).toArray();
        populatePipeFilter();
        if (!installedModelBackends_.isEmpty()) {
            rebuildInstalledTable();
        }
        return;
    }

    if (endpoint == QStringLiteral("runtime")) {
        runtimeProviders_ = response.value(QStringLiteral("runtime")).toObject()
                                .value(QStringLiteral("providers")).toArray();
        return;
    }

    if (endpoint == QStringLiteral("models")) {
        installedModelBackends_ = response.value(QStringLiteral("backends")).toArray();
        populatePipeFilter();
        rebuildInstalledTable();
        return;
    }

    if (endpoint == QStringLiteral("jobs")) {
        modelJobs_ = response.value(QStringLiteral("jobs")).toArray();
        populateJobsTable();
        return;
    }

    if (endpoint.endsWith(QStringLiteral("/models/install"))) {
        const QJsonObject job = response.value(QStringLiteral("job")).toObject();
        emit statusMessage(
            tr("Model download queued: %1").arg(job.value(QStringLiteral("model")).toString(
                job.value(QStringLiteral("id")).toString())),
            7000);
        if (expectingPullDialogInstall_) {
            expectingPullDialogInstall_ = false;
            if (tabs_) {
                tabs_->setCurrentIndex(1);
            }
        }
        refreshJobs();
        return;
    }

    if (endpoint.endsWith(QStringLiteral("/models/delete"))) {
        if (bulkDeleting_) {
            const QString deleted = response.value(QStringLiteral("deleted_model")).toString(activeDelete_.modelId);
            deleteSucceeded_.append(deleted);
            deleteReclaimedBytes_ += activeDelete_.sizeBytes;
            checkedKeys_.remove(activeDelete_.key);
            ++deleteCompletedCount_;
            dispatchNextDelete();
        } else {
            emit statusMessage(
                tr("Removed model: %1").arg(response.value(QStringLiteral("deleted_model")).toString()),
                6000);
            refreshInstalled();
        }
        return;
    }

    if (!pendingCancelJobId_.isEmpty()
        && endpoint == QStringLiteral("jobs/") + pendingCancelJobId_ + QStringLiteral("/cancel")) {
        pendingCancelJobId_.clear();
        emit statusMessage(tr("Download cancellation requested."), 5000);
        refreshJobs();
    }
}

void ModelsJobsPage::handleFailure(const QString &endpoint, const QString &message)
{
    if (endpoint == QStringLiteral("models")) {
        inventoryErrorBanner_->setText(tr("Model inventory unavailable: %1").arg(message));
        inventoryErrorBanner_->setVisible(true);
        installedSummaryLabel_->setText(tr("Failed to load installed models."));
        return;
    }

    if (endpoint.endsWith(QStringLiteral("/models/delete"))) {
        if (bulkDeleting_) {
            deleteFailures_.append(tr("%1 — %2").arg(activeDelete_.modelId, message));
            ++deleteCompletedCount_;
            dispatchNextDelete();
        } else {
            QMessageBox::warning(this, tr("Model Removal Refused"), message);
            emit statusMessage(tr("Model removal failed: %1").arg(message), 7000);
        }
        return;
    }

    if (endpoint.endsWith(QStringLiteral("/models/install"))) {
        expectingPullDialogInstall_ = false;
        QMessageBox::warning(this, tr("Model Pull Failed"), message);
        emit statusMessage(tr("Model pull failed: %1").arg(message), 7000);
        return;
    }

    if (!pendingCancelJobId_.isEmpty()
        && endpoint == QStringLiteral("jobs/") + pendingCancelJobId_ + QStringLiteral("/cancel")) {
        pendingCancelJobId_.clear();
        QMessageBox::warning(this, tr("Cancel Download Failed"), message);
    }
}

void ModelsJobsPage::populatePipeFilter()
{
    if (!pipeFilterCombo_) {
        return;
    }
    const QSignalBlocker blocker(pipeFilterCombo_);
    const QString prev = pipeFilterCombo_->currentData().toString();
    pipeFilterCombo_->clear();
    pipeFilterCombo_->addItem(tr("All pipes"), QString());

    QSet<QString> seen;
    for (const QJsonValue &v : installedModelBackends_) {
        const QJsonObject b = v.toObject().value(QStringLiteral("backend")).toObject();
        const QString id = b.value(QStringLiteral("id")).toString();
        if (id.isEmpty() || seen.contains(id)) {
            continue;
        }
        seen.insert(id);
        QJsonObject meta;
        for (const QJsonValue &mv : backends_) {
            if (mv.toObject().value(QStringLiteral("id")).toString() == id) {
                meta = mv.toObject();
                break;
            }
        }
        pipeFilterCombo_->addItem(compactPipeLabel(b, meta), id);
    }

    const int idx = pipeFilterCombo_->findData(prev);
    if (idx >= 0) {
        pipeFilterCombo_->setCurrentIndex(idx);
    }
}

void ModelsJobsPage::rebuildInstalledTable()
{
    const bool groupShared = groupSharedStoresCheck_ ? groupSharedStoresCheck_->isChecked() : true;
    const AggregatedInstalledInventory inv = aggregateInstalledModels(
        installedModelBackends_, backends_, providers_, groupShared);
    aggregatedRows_ = inv.rows;

    // Prune checked keys that no longer exist
    QSet<QString> validKeys;
    for (const InstalledModelRow &r : aggregatedRows_) {
        validKeys.insert(r.key);
    }
    checkedKeys_.intersect(validKeys);

    // Inline error banner
    if (inv.errors.isEmpty()) {
        inventoryErrorBanner_->setVisible(false);
    } else {
        QStringList parts;
        for (const InstalledInventoryError &e : inv.errors) {
            parts << tr("%1: %2").arg(e.backendName, e.error);
        }
        inventoryErrorBanner_->setText(tr("Some backend inventories reported errors — %1")
                                           .arg(parts.join(QStringLiteral("  |  "))));
        inventoryErrorBanner_->setVisible(true);
    }

    const QString needle = filterEdit_ ? filterEdit_->text().trimmed().toLower() : QString();
    const QString pipeFilter = pipeFilterCombo_ ? pipeFilterCombo_->currentData().toString() : QString();

    visibleRows_.clear();
    for (const InstalledModelRow &r : aggregatedRows_) {
        if (matchesInstalledModelFilter(r, needle, pipeFilter)) {
            visibleRows_.append(r);
        }
    }

    updatingTable_ = true;
    const bool wasSorting = installedTable_->isSortingEnabled();
    const int sortCol = installedTable_->horizontalHeader()->sortIndicatorSection();
    const Qt::SortOrder sortOrder = installedTable_->horizontalHeader()->sortIndicatorOrder();
    installedTable_->setSortingEnabled(false);
    installedTable_->setRowCount(visibleRows_.size());

    for (int i = 0; i < visibleRows_.size(); ++i) {
        const InstalledModelRow &r = visibleRows_.at(i);

        auto *modelItem = new QTableWidgetItem(r.modelId);
        modelItem->setData(kRoleRowKey, r.key);
        Qt::ItemFlags flags = modelItem->flags() & ~Qt::ItemIsEditable;
        if (r.canDelete) {
            flags |= Qt::ItemIsUserCheckable;
            modelItem->setCheckState(checkedKeys_.contains(r.key) ? Qt::Checked : Qt::Unchecked);
        } else {
            modelItem->setForeground(QBrush(QColor(QStringLiteral("#94a3b8"))));
        }
        modelItem->setFlags(flags);

        QStringList tipLines;
        tipLines << tr("Model: %1").arg(r.modelId);
        if (!r.format.isEmpty()) {
            tipLines << tr("Format: %1").arg(r.format);
        }
        if (!r.digest.isEmpty()) {
            tipLines << tr("Digest: %1").arg(r.digest.left(18));
        }
        if (!r.storePath.isEmpty()) {
            tipLines << tr("Store path: %1").arg(r.storePath);
        }
        tipLines << tr("Consumer backends: %1").arg(r.consumerBackendIds.join(QStringLiteral(", ")));
        if (!r.canDelete) {
            tipLines << tr("Read-only inventory (provider adapter unavailable for deletion).");
        }
        modelItem->setToolTip(tipLines.join(QLatin1Char('\n')));

        auto *sizeItem = new SizeTableItem(fmtModelBytes(r.sizeBytes), r.sizeBytes);
        auto *specItem = roCell(formatSpec(r.parameterSize, r.quantization));
        auto *familyItem = roCell(r.family.isEmpty() ? QStringLiteral("—") : r.family);
        auto *storeItem = roCell(r.storeLabel);
        if (!r.storePath.isEmpty()) {
            storeItem->setToolTip(r.storePath);
        }
        auto *pipesItem = roCell(r.consumerPipeLabels.join(QStringLiteral(", ")));
        pipesItem->setToolTip(r.consumerBackendIds.join(QStringLiteral(", ")));

        installedTable_->setItem(i, 0, modelItem);
        installedTable_->setItem(i, 1, sizeItem);
        installedTable_->setItem(i, 2, specItem);
        installedTable_->setItem(i, 3, familyItem);
        installedTable_->setItem(i, 4, storeItem);
        installedTable_->setItem(i, 5, pipesItem);
    }

    if (wasSorting) {
        installedTable_->setSortingEnabled(true);
        if (sortCol >= 0 && sortCol < installedTable_->columnCount()) {
            installedTable_->sortItems(sortCol, sortOrder);
        }
    }
    updatingTable_ = false;
    updateSelectionSummary();
}

void ModelsJobsPage::handleInstalledItemChanged(QTableWidgetItem *item)
{
    if (updatingTable_ || !item || item->column() != 0) {
        return;
    }
    if (!(item->flags() & Qt::ItemIsUserCheckable)) {
        return;
    }
    const QString key = item->data(kRoleRowKey).toString();
    if (key.isEmpty()) {
        return;
    }
    if (item->checkState() == Qt::Checked) {
        checkedKeys_.insert(key);
    } else {
        checkedKeys_.remove(key);
    }
    updateSelectionSummary();
}

QList<ModelsJobsPage::PendingDeleteItem> ModelsJobsPage::collectTargetsForRemoval() const
{
    QHash<QString, InstalledModelRow> byKey;
    for (const InstalledModelRow &r : aggregatedRows_) {
        byKey.insert(r.key, r);
    }

    QList<PendingDeleteItem> targets;
    if (!checkedKeys_.isEmpty()) {
        for (const InstalledModelRow &r : aggregatedRows_) {
            if (checkedKeys_.contains(r.key) && r.canDelete) {
                targets.append(PendingDeleteItem{r.key, r.primaryDeleteBackendId, r.modelId, r.sizeBytes});
            }
        }
        return targets;
    }

    // Fall back to highlighted rows when nothing is checked
    if (!installedTable_ || !installedTable_->selectionModel()) {
        return targets;
    }
    QSet<QString> seen;
    const QModelIndexList rows = installedTable_->selectionModel()->selectedRows();
    for (const QModelIndex &idx : rows) {
        auto *item = installedTable_->item(idx.row(), 0);
        if (!item) {
            continue;
        }
        const QString key = item->data(kRoleRowKey).toString();
        if (key.isEmpty() || seen.contains(key)) {
            continue;
        }
        seen.insert(key);
        const auto it = byKey.constFind(key);
        if (it != byKey.constEnd() && it->canDelete) {
            targets.append(PendingDeleteItem{it->key, it->primaryDeleteBackendId, it->modelId, it->sizeBytes});
        }
    }
    return targets;
}

void ModelsJobsPage::updateSelectionSummary()
{
    if (bulkDeleting_) {
        return;
    }

    double totalBytes = 0.0;
    for (const InstalledModelRow &r : aggregatedRows_) {
        totalBytes += r.sizeBytes;
    }

    bool anyVisibleDeletable = false;
    for (const InstalledModelRow &r : visibleRows_) {
        if (r.canDelete) {
            anyVisibleDeletable = true;
            break;
        }
    }

    const QList<PendingDeleteItem> targets = collectTargetsForRemoval();
    double targetBytes = 0.0;
    for (const PendingDeleteItem &t : targets) {
        targetBytes += t.sizeBytes;
    }

    const bool grouped = groupSharedStoresCheck_ && groupSharedStoresCheck_->isChecked();
    QString summary;
    if (visibleRows_.size() == aggregatedRows_.size()) {
        summary = tr("%1 %2 · %3 on disk")
                      .arg(aggregatedRows_.size())
                      .arg(grouped ? tr("unique model(s)") : tr("model row(s)"),
                           fmtModelBytes(totalBytes));
    } else {
        summary = tr("Showing %1 of %2 %3 · %4 total")
                      .arg(visibleRows_.size())
                      .arg(aggregatedRows_.size())
                      .arg(grouped ? tr("unique models") : tr("rows"),
                           fmtModelBytes(totalBytes));
    }

    const bool usingChecks = !checkedKeys_.isEmpty();
    if (!targets.isEmpty()) {
        summary += tr("  ·  %1 %2 (%3)")
                       .arg(targets.size())
                       .arg(usingChecks ? tr("checked") : tr("selected"),
                            fmtModelBytes(targetBytes));
    }
    installedSummaryLabel_->setText(summary);

    checkVisibleButton_->setEnabled(anyVisibleDeletable);
    clearChecksButton_->setEnabled(!checkedKeys_.isEmpty());
    removeSelectedButton_->setEnabled(!targets.isEmpty());

    if (targets.isEmpty()) {
        removeSelectedButton_->setText(tr("Remove Selected…"));
    } else if (targets.size() == 1) {
        removeSelectedButton_->setText(
            tr("Remove %1 (%2)…").arg(targets.first().modelId, fmtModelBytes(targetBytes)));
    } else {
        removeSelectedButton_->setText(
            tr("Remove %1 %2 (%3)…")
                .arg(targets.size())
                .arg(usingChecks ? tr("Checked") : tr("Selected"), fmtModelBytes(targetBytes)));
    }
}

void ModelsJobsPage::startBulkRemoval()
{
    if (!api_ || bulkDeleting_) {
        return;
    }
    const QList<PendingDeleteItem> targets = collectTargetsForRemoval();
    if (targets.isEmpty()) {
        return;
    }

    double totalBytes = 0.0;
    QStringList listLines;
    for (const PendingDeleteItem &t : targets) {
        totalBytes += t.sizeBytes;
        listLines << QStringLiteral("• %1  (%2, via %3)")
                         .arg(t.modelId, fmtModelBytes(t.sizeBytes), t.backendId);
    }

    QDialog dlg(this);
    dlg.setWindowTitle(targets.size() == 1 ? tr("Confirm Model Removal") : tr("Confirm Bulk Model Removal"));
    dlg.setMinimumWidth(480);
    auto *lay = new QVBoxLayout(&dlg);
    auto *lead = new QLabel(
        targets.size() == 1
            ? tr("Remove '%1' (%2) from Romy's managed model store?")
                  .arg(targets.first().modelId, fmtModelBytes(totalBytes))
            : tr("Remove %1 models (%2 total) from Romy's managed model store?")
                  .arg(targets.size())
                  .arg(fmtModelBytes(totalBytes)),
        &dlg);
    lead->setWordWrap(true);
    lay->addWidget(lead);

    auto *preview = new QPlainTextEdit(&dlg);
    preview->setReadOnly(true);
    preview->setPlainText(listLines.join(QLatin1Char('\n')));
    preview->setMaximumHeight(qMin(220, 32 + targets.size() * 22));
    lay->addWidget(preview);

    auto *safetyNote = new QLabel(
        tr("Models are removed sequentially through Romy Core. Core automatically refuses "
           "removal for any model that is currently loaded, downloading, or assigned to a capability."),
        &dlg);
    safetyNote->setObjectName(QStringLiteral("pageSubtitle"));
    safetyNote->setWordWrap(true);
    lay->addWidget(safetyNote);

    auto *btns = new QDialogButtonBox(QDialogButtonBox::Cancel, &dlg);
    auto *confirmBtn = btns->addButton(
        targets.size() == 1 ? tr("Remove Model") : tr("Remove %1 Models").arg(targets.size()),
        QDialogButtonBox::AcceptRole);
    confirmBtn->setObjectName(QStringLiteral("dangerBtn"));
    connect(btns, &QDialogButtonBox::accepted, &dlg, &QDialog::accept);
    connect(btns, &QDialogButtonBox::rejected, &dlg, &QDialog::reject);
    lay->addWidget(btns);

    if (dlg.exec() != QDialog::Accepted) {
        return;
    }

    bulkDeleting_ = true;
    deleteQueue_ = targets;
    deleteTotalCount_ = targets.size();
    deleteCompletedCount_ = 0;
    deleteReclaimedBytes_ = 0.0;
    deleteSucceeded_.clear();
    deleteFailures_.clear();

    removeSelectedButton_->setEnabled(false);
    checkVisibleButton_->setEnabled(false);
    clearChecksButton_->setEnabled(false);
    refreshInstalledButton_->setEnabled(false);
    pullModelButton_->setEnabled(false);

    dispatchNextDelete();
}

void ModelsJobsPage::dispatchNextDelete()
{
    if (deleteQueue_.isEmpty()) {
        finishBulkRemoval();
        return;
    }

    activeDelete_ = deleteQueue_.takeFirst();
    const int step = deleteCompletedCount_ + 1;
    installedSummaryLabel_->setText(
        tr("Removing %1 of %2: %3…").arg(step).arg(deleteTotalCount_).arg(activeDelete_.modelId));
    removeSelectedButton_->setText(tr("Removing %1/%2…").arg(step).arg(deleteTotalCount_));

    api_->postJson(
        QStringLiteral("backends/") + activeDelete_.backendId + QStringLiteral("/models/delete"),
        QJsonObject{
            {QStringLiteral("model"), activeDelete_.modelId},
            {QStringLiteral("approved"), true},
        });
}

void ModelsJobsPage::finishBulkRemoval()
{
    bulkDeleting_ = false;
    refreshInstalledButton_->setEnabled(true);
    pullModelButton_->setEnabled(true);

    QString msg;
    if (deleteFailures_.isEmpty()) {
        msg = tr("Removed %1 model(s) · %2 reclaimed.")
                  .arg(deleteSucceeded_.size())
                  .arg(fmtModelBytes(deleteReclaimedBytes_));
    } else {
        msg = tr("Removed %1 of %2 model(s) (%3 reclaimed); %4 skipped/refused.")
                  .arg(deleteSucceeded_.size())
                  .arg(deleteTotalCount_)
                  .arg(fmtModelBytes(deleteReclaimedBytes_))
                  .arg(deleteFailures_.size());
    }
    emit statusMessage(msg, 8000);

    if (!deleteFailures_.isEmpty()) {
        QMessageBox::warning(
            this,
            tr("Some Models Were Not Removed"),
            tr("%1\n\nSkipped or refused by Romy Core:\n%2")
                .arg(msg, deleteFailures_.join(QLatin1Char('\n'))));
    }

    refreshInstalled();
}

bool ModelsJobsPage::isBackendManaged(const QString &backendId) const
{
    for (const QJsonValue &v : runtimeProviders_) {
        const QJsonObject rt = v.toObject();
        if (rt.value(QStringLiteral("backend_id")).toString() == backendId) {
            return rt.value(QStringLiteral("management")).toString() == QStringLiteral("managed");
        }
    }
    return false;
}

bool ModelsJobsPage::isProviderLifecycleAvailable(const QString &providerId) const
{
    for (const QJsonValue &v : providers_) {
        const QJsonObject p = v.toObject();
        if (p.value(QStringLiteral("id")).toString() == providerId
            && p.value(QStringLiteral("status")).toString() == QStringLiteral("available")) {
            return true;
        }
    }
    return false;
}

void ModelsJobsPage::openPullModelDialog()
{
    if (!api_) {
        return;
    }

    QDialog dlg(this);
    dlg.setWindowTitle(tr("Pull Model by Identifier"));
    dlg.setMinimumWidth(460);

    auto *lay = new QVBoxLayout(&dlg);
    auto *hint = new QLabel(
        tr("Download a model directly through a Romy-managed backend. For hardware-gated browsing and "
           "Library search, use Models & Tools in the sidebar."),
        &dlg);
    hint->setObjectName(QStringLiteral("pageSubtitle"));
    hint->setWordWrap(true);
    lay->addWidget(hint);

    auto *form = new QFormLayout;
    auto *modelEdit = new QLineEdit(&dlg);
    modelEdit->setPlaceholderText(tr("e.g. devstral:latest, qwen2.5-coder:32b"));

    auto *backendCombo = new QComboBox(&dlg);
    for (const QJsonValue &v : backends_) {
        const QJsonObject b = v.toObject();
        if (!b.value(QStringLiteral("enabled")).toBool()) {
            continue;
        }
        const QString id = b.value(QStringLiteral("id")).toString();
        const QString provider = b.value(QStringLiteral("provider")).toString();
        if (!runtimeProviders_.isEmpty() && !isBackendManaged(id)) {
            continue;
        }
        if (!isProviderLifecycleAvailable(provider)) {
            continue;
        }
        const QString name = b.value(QStringLiteral("display_label")).toString(
            b.value(QStringLiteral("name")).toString(id));
        backendCombo->addItem(tr("%1 — %2 (%3)").arg(name, provider, id), id);
    }

    form->addRow(tr("Model ID"), modelEdit);
    form->addRow(tr("Target backend"), backendCombo);
    if (!modelStorageRoot_.isEmpty()) {
        auto *rootLbl = new QLabel(modelStorageRoot_, &dlg);
        rootLbl->setObjectName(QStringLiteral("pageSubtitle"));
        rootLbl->setTextInteractionFlags(Qt::TextSelectableByMouse);
        form->addRow(tr("Model root"), rootLbl);
    }
    lay->addLayout(form);

    auto *btnRow = new QHBoxLayout;
    auto *openCatalogBtn = new QPushButton(tr("Browse Models && Tools →"), &dlg);
    connect(openCatalogBtn, &QPushButton::clicked, &dlg, [this, &dlg]() {
        dlg.reject();
        emit openCatalogRequested();
    });
    auto *btns = new QDialogButtonBox(QDialogButtonBox::Cancel, &dlg);
    auto *pullBtn = btns->addButton(tr("Start Download"), QDialogButtonBox::AcceptRole);
    pullBtn->setObjectName(QStringLiteral("primaryBtn"));
    pullBtn->setEnabled(backendCombo->count() > 0);
    connect(btns, &QDialogButtonBox::accepted, &dlg, &QDialog::accept);
    connect(btns, &QDialogButtonBox::rejected, &dlg, &QDialog::reject);

    btnRow->addWidget(openCatalogBtn);
    btnRow->addStretch(1);
    btnRow->addWidget(btns);
    lay->addLayout(btnRow);

    if (backendCombo->count() == 0) {
        QMessageBox::warning(this, tr("No Managed Backends"),
                             tr("Enable a managed provider backend before pulling a model."));
        return;
    }

    modelEdit->setFocus();
    if (dlg.exec() != QDialog::Accepted) {
        return;
    }

    const QString model = modelEdit->text().trimmed();
    const QString backendId = backendCombo->currentData().toString();
    if (model.isEmpty() || backendId.isEmpty()) {
        return;
    }

    expectingPullDialogInstall_ = true;
    api_->postJson(
        QStringLiteral("backends/") + backendId + QStringLiteral("/models/install"),
        QJsonObject{
            {QStringLiteral("model"), model},
            {QStringLiteral("approved"), true},
        });
}

void ModelsJobsPage::populateJobsTable()
{
    const QString prevSelected = selectedJobId();
    jobsTable_->setRowCount(0);

    int activeCount = 0;
    int totalInstallJobs = 0;
    int restoreRow = -1;

    for (const QJsonValue &jobVal : modelJobs_) {
        const QJsonObject job = jobVal.toObject();
        if (job.value(QStringLiteral("type")).toString() != QStringLiteral("model.install")) {
            continue;
        }
        ++totalInstallJobs;
        const QString id = job.value(QStringLiteral("id")).toString();
        const QString status = job.value(QStringLiteral("status")).toString();
        if (status == QStringLiteral("queued")
            || status == QStringLiteral("running")
            || status == QStringLiteral("cancelling")) {
            ++activeCount;
        }

        const int row = jobsTable_->rowCount();
        jobsTable_->insertRow(row);
        if (!prevSelected.isEmpty() && id == prevSelected) {
            restoreRow = row;
        }

        auto *modelCell = roCell(job.value(QStringLiteral("model")).toString());
        modelCell->setData(kRoleJobId, id);

        auto *statusCell = roCell(status);
        if (status == QStringLiteral("running") || status == QStringLiteral("queued")) {
            statusCell->setForeground(QBrush(QColor(QStringLiteral("#fbbf24"))));
        } else if (status == QStringLiteral("succeeded") || status == QStringLiteral("completed")) {
            statusCell->setForeground(QBrush(QColor(QStringLiteral("#34d399"))));
        } else if (status == QStringLiteral("failed") || status == QStringLiteral("cancelled")) {
            statusCell->setForeground(QBrush(QColor(QStringLiteral("#f87171"))));
        }

        const qint64 completed = qint64(job.value(QStringLiteral("bytes_completed")).toDouble());
        const qint64 total = qint64(job.value(QStringLiteral("bytes_total")).toDouble());
        const QString xfer = total > 0
            ? fmtModelBytes(double(completed)) + QStringLiteral(" / ") + fmtModelBytes(double(total))
            : tr("—");

        QString message = job.value(QStringLiteral("message")).toString();
        const QString error = job.value(QStringLiteral("error")).toString();
        if (!error.isEmpty()) {
            message += QStringLiteral(" — ") + error;
        }

        jobsTable_->setItem(row, 0, modelCell);
        jobsTable_->setItem(row, 1, roCell(job.value(QStringLiteral("backend_id")).toString()));
        jobsTable_->setItem(row, 2, statusCell);
        jobsTable_->setItem(row, 3, roCell(QStringLiteral("%1%").arg(
            job.value(QStringLiteral("progress")).toDouble(), 0, 'f', 1)));
        jobsTable_->setItem(row, 4, roCell(xfer));
        jobsTable_->setItem(row, 5, roCell(message));
    }

    if (restoreRow >= 0) {
        jobsTable_->selectRow(restoreRow);
    } else if (jobsTable_->currentRow() < 0) {
        cancelJobButton_->setEnabled(false);
    }

    if (tabs_) {
        tabs_->setTabText(
            1, activeCount > 0 ? tr("Download Jobs (%1 active)").arg(activeCount) : tr("Download Jobs"));
    }
    jobsSummaryLabel_->setText(
        tr("%1 download job(s) · %2 active").arg(totalInstallJobs).arg(activeCount));
}

QString ModelsJobsPage::selectedJobId() const
{
    const int row = jobsTable_ ? jobsTable_->currentRow() : -1;
    if (row < 0 || !jobsTable_->item(row, 0)) {
        return {};
    }
    return jobsTable_->item(row, 0)->data(kRoleJobId).toString();
}

void ModelsJobsPage::cancelSelectedJob()
{
    if (!api_) {
        return;
    }
    const QString id = selectedJobId();
    if (id.isEmpty()) {
        return;
    }
    const auto answer = QMessageBox::question(
        this,
        tr("Cancel Model Download"),
        tr("Cancel the selected active model download? Partial transfer files will be cleaned up."),
        QMessageBox::Yes | QMessageBox::Cancel,
        QMessageBox::Cancel);
    if (answer == QMessageBox::Yes) {
        pendingCancelJobId_ = id;
        api_->postJson(QStringLiteral("jobs/") + id + QStringLiteral("/cancel"), {});
    }
}
