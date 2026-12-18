#include "catalog_page.h"
#include "models_jobs_page.h"

#include <QAbstractItemView>
#include <QBrush>
#include <QColor>
#include <QComboBox>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFileDialog>
#include <QFormLayout>
#include <QAction>
#include <QMenu>
#include <QSet>
#include <QGroupBox>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QTableWidget>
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

} // namespace

CatalogPage::CatalogPage(CoreApiClient *api, QWidget *parent)
    : QWidget(parent)
    , api_(api)
{
    auto *layout = new QVBoxLayout(this);
    layout->setSpacing(10);

    hardwareBanner_ = new QLabel(
        tr("One catalog for models and tools. Green = fits all detected pipes; orange = fits selected pipes; red = blocked by the automatic hardware filter."),
        this);
    hardwareBanner_->setObjectName(QStringLiteral("pageSubtitle"));
    hardwareBanner_->setWordWrap(true);
    layout->addWidget(hardwareBanner_);

    auto *controls = new QHBoxLayout;
    categoryCombo_ = new QComboBox(this);
    categoryCombo_->addItem(tr("Everything"), QString());
    categoryCombo_->addItem(tr("Starter Coach"), QStringLiteral("coach"));
    categoryCombo_->addItem(tr("General Chat"), QStringLiteral("chat"));
    categoryCombo_->addItem(tr("Coding"), QStringLiteral("code"));
    categoryCombo_->addItem(tr("Image Generation"), QStringLiteral("image"));
    categoryCombo_->addItem(tr("Vision"), QStringLiteral("vision"));
    categoryCombo_->addItem(tr("Embeddings"), QStringLiteral("embeddings"));
    categoryCombo_->addItem(tr("Speech"), QStringLiteral("speech"));
    categoryCombo_->addItem(tr("Runtimes & Tools"), QStringLiteral("runtime"));
    categoryCombo_->addItem(tr("Local Imports"), QStringLiteral("import"));

    filterEdit_ = new QLineEdit(this);
    filterEdit_->setClearButtonEnabled(true);
    filterEdit_->setPlaceholderText(tr("Find models or tools… press Enter to search the live library"));

    auto *refreshBtn = new QPushButton(tr("Refresh"), this);
    auto *importLocalBtn = new QPushButton(tr("Import from disk…"), this);
    importLocalBtn->setToolTip(tr("Preview and safely copy a local GGUF or checkpoint into Romy's managed store."));

    controls->addWidget(categoryCombo_);
    controls->addWidget(filterEdit_, 1);
    controls->addWidget(importLocalBtn);
    controls->addWidget(refreshBtn);
    layout->addLayout(controls);

    auto *catalogGroup = new QGroupBox(tr("Models, Tools & Pipelines — one operating list"), this);
    auto *catalogLayout = new QVBoxLayout(catalogGroup);
    catalogTable_ = new QTableWidget(catalogGroup);
    initCatalogTable(catalogTable_, {
        tr("Model / Tool"), tr("Pipeline Fit"), tr("Assigned Functions"), tr("Provider"),
        tr("Size"), tr("Hardware Fit"), tr("Compute Pipe"), tr("State"), tr("Details")
    });
    catalogTable_->setSelectionMode(QAbstractItemView::SingleSelection);
    catalogTable_->setContextMenuPolicy(Qt::CustomContextMenu);
    catalogTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::Stretch);
    catalogTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(6, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(7, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(8, QHeaderView::Stretch);
    catalogLayout->addWidget(catalogTable_, 1);
    layout->addWidget(catalogGroup, 1);

    statusLabel_ = new QLabel(tr("Loading models, tools, and installed inventory…"), this);
    statusLabel_->setWordWrap(true);
    layout->addWidget(statusLabel_);

    connect(refreshBtn, &QPushButton::clicked, this, &CatalogPage::refresh);
    connect(importLocalBtn, &QPushButton::clicked, this, &CatalogPage::openLocalImportDialog);
    connect(categoryCombo_, qOverload<int>(&QComboBox::currentIndexChanged),
            this, [this](int) { populateCatalog(); });
    connect(filterEdit_, &QLineEdit::textChanged,
            this, [this](const QString &) { populateCatalog(); });
    connect(filterEdit_, &QLineEdit::returnPressed, this, &CatalogPage::searchOllamaLibrary);
    connect(catalogTable_, &QTableWidget::itemSelectionChanged, this, &CatalogPage::updateActionButtons);
    connect(catalogTable_, &QTableWidget::customContextMenuRequested, this, [this](const QPoint &pos) {
        const int row = catalogTable_->rowAt(pos.y());
        if (row < 0) return;
        catalogTable_->setCurrentCell(row, 0);
        const QJsonObject entry = selectedCatalogEntry();
        if (entry.isEmpty()) return;

        const QJsonObject item = entry.value(QStringLiteral("item")).toObject();
        const QJsonObject installed = entry.value(QStringLiteral("installed_model")).toObject();
        const bool isRuntime = entry.value(QStringLiteral("source")).toString() == QStringLiteral("runtime");
        const bool isImport = entry.value(QStringLiteral("source")).toString() == QStringLiteral("import");
        const bool isInstalled = entry.value(QStringLiteral("already_installed")).toBool();
        const QString installState = entry.value(QStringLiteral("install_state")).toString();
        const QString name = item.value(QStringLiteral("name")).toString();

        QMenu menu(this);
        if (isRuntime) {
            const QJsonObject pipe = entry.value(QStringLiteral("live_pipe")).toObject();
            const QString backendId = pipe.value(QStringLiteral("backend_id")).toString();
            const QString state = pipe.value(QStringLiteral("state")).toString();
            const bool managed = pipe.value(QStringLiteral("managed")).toBool();
            const bool enabled = pipe.value(QStringLiteral("enabled")).toBool();
            if (!managed) {
                QAction *external = menu.addAction(tr("External runtime · read-only"));
                external->setEnabled(false);
            } else if (!enabled) {
                QAction *disabled = menu.addAction(tr("Compute pipe is disabled"));
                disabled->setEnabled(false);
            } else if (state == QStringLiteral("running")) {
                QAction *stop = menu.addAction(tr("Stop %1").arg(name));
                connect(stop, &QAction::triggered, this, [this, backendId]() {
                    if (api_) api_->postJson(QStringLiteral("runtime/providers/")
                        + QString::fromUtf8(QUrl::toPercentEncoding(backendId))
                        + QStringLiteral("/stop"), {});
                });
            } else {
                QAction *start = menu.addAction(tr("Start %1").arg(name));
                connect(start, &QAction::triggered, this, [this, backendId]() {
                    if (api_) api_->postJson(QStringLiteral("runtime/providers/")
                        + QString::fromUtf8(QUrl::toPercentEncoding(backendId))
                        + QStringLiteral("/start"), {});
                });
            }
            if (managed) {
                QAction *verify = menu.addAction(tr("Verify Romy ownership"));
                connect(verify, &QAction::triggered, this, [this, backendId]() {
                    if (api_) api_->postJson(QStringLiteral("ownership/runtimes/")
                        + QString::fromUtf8(QUrl::toPercentEncoding(backendId))
                        + QStringLiteral("/attest"), {});
                });
            }
        } else if (isImport) {
            const QJsonObject record = entry.value(QStringLiteral("import_record")).toObject();
            const QString importStatus = record.value(QStringLiteral("status")).toString();
            if (importStatus == QStringLiteral("verified_retained")) {
                QAction *removeOriginal = menu.addAction(tr("Remove original file (verified Romy copy remains)…"));
                connect(removeOriginal, &QAction::triggered, this, [this, record]() {
                    const QString source = record.value(QStringLiteral("source_path")).toString();
                    const QString destination = record.value(QStringLiteral("destination_path")).toString();
                    if (QMessageBox::warning(this, tr("Remove original source file"),
                            tr("Permanently remove the original file? Romy's verified managed copy will remain.\n\nOriginal: %1\nManaged copy: %2")
                                .arg(source, destination),
                            QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel) != QMessageBox::Yes) return;
                    const QString id = record.value(QStringLiteral("id")).toString();
                    api_->postJson(QStringLiteral("manage/imports/")
                        + QString::fromUtf8(QUrl::toPercentEncoding(id))
                        + QStringLiteral("/remove-source"),
                        QJsonObject{
                            {QStringLiteral("approved"), true},
                            {QStringLiteral("confirm_source_path"), source}
                        });
                });
            } else {
                QAction *state = menu.addAction(tr("Import state: %1").arg(importStatus));
                state->setEnabled(false);
            }
        } else if (installState == QStringLiteral("installing") || installState == QStringLiteral("cancelling")) {
            QAction *cancel = menu.addAction(tr("Cancel download"));
            cancel->setEnabled(installState == QStringLiteral("installing")
                               && !entry.value(QStringLiteral("install_job_id")).toString().isEmpty());
            connect(cancel, &QAction::triggered, this, &CatalogPage::cancelSelectedDownload);
        } else if (isInstalled) {
            QAction *remove = menu.addAction(tr("Uninstall %1…").arg(name));
            remove->setEnabled(installed.value(QStringLiteral("can_delete")).toBool());
            connect(remove, &QAction::triggered, this, &CatalogPage::uninstallSelectedModel);
        } else {
            const bool autoInstallable = item.value(QStringLiteral("auto_installable")).toBool()
                || entry.value(QStringLiteral("source")).toString() == QStringLiteral("ollama_library");
            QMenu *installMenu = menu.addMenu(tr("Install %1 via…").arg(name));
            installMenu->setEnabled(entry.value(QStringLiteral("selectable")).toBool() && autoInstallable);

            const QString bestPipeId = entry.value(QStringLiteral("best_pipe_id")).toString();
            const QString bestPipeLabel = entry.value(QStringLiteral("best_pipe_label")).toString();
            QAction *automatic = installMenu->addAction(bestPipeLabel.isEmpty()
                ? tr("Automatic · let Romy choose the best fit")
                : tr("Best fit · %1").arg(bestPipeLabel));
            connect(automatic, &QAction::triggered, this, [this, bestPipeId]() {
                installSelectedItem(bestPipeId);
            });

            bool hasProviderTarget = false;
            for (const QJsonValue &pipeValue : livePipes_) {
                const QJsonObject pipe = pipeValue.toObject();
                if (!pipe.value(QStringLiteral("managed")).toBool()
                    || !pipe.value(QStringLiteral("enabled")).toBool()
                    || pipe.value(QStringLiteral("provider")).toString().compare(
                        item.value(QStringLiteral("provider")).toString(), Qt::CaseInsensitive) != 0) {
                    continue;
                }
                hasProviderTarget = true;
                const QString backendId = pipe.value(QStringLiteral("backend_id")).toString();
                if (backendId.isEmpty() || backendId == bestPipeId) continue;
                const QString label = pipe.value(QStringLiteral("display_label")).toString(
                    pipe.value(QStringLiteral("name")).toString(backendId));
                QAction *via = installMenu->addAction(tr("%1").arg(label));
                connect(via, &QAction::triggered, this, [this, backendId]() {
                    installSelectedItem(backendId);
                });
            }
            if (!hasProviderTarget && item.value(QStringLiteral("provider")).toString() == QStringLiteral("ollama")) {
                QAction *noTarget = installMenu->addAction(tr("No enabled Romy-managed Ollama pipe"));
                noTarget->setEnabled(false);
            }
        }

        if (!isRuntime && !isImport) {
        menu.addSeparator();
        QMenu *assignMenu = menu.addMenu(tr("Assign this model to…"));
        QMenu *clearMenu = menu.addMenu(tr("Remove assignment from…"));
        const QString installedModel = installed.value(QStringLiteral("model_id")).toString();
        const QString installedBackend = installed.value(QStringLiteral("delete_backend_id")).toString();
        const bool canAssign = isInstalled && !installedModel.isEmpty() && !installedBackend.isEmpty();
        assignMenu->setEnabled(canAssign && !functionCapabilities_.isEmpty());
        clearMenu->setEnabled(canAssign);

        for (const QJsonValue &capValue : functionCapabilities_) {
            const QJsonObject cap = capValue.toObject();
            const QString capabilityId = cap.value(QStringLiteral("id")).toString();
            if (capabilityId.isEmpty()) continue;
            const QString capabilityName = cap.value(QStringLiteral("name")).toString(capabilityId);
            const QJsonObject assignment = assignments_.value(capabilityId).toObject();
            const bool assignedHere =
                assignment.value(QStringLiteral("model")).toString().compare(installedModel, Qt::CaseInsensitive) == 0
                && assignment.value(QStringLiteral("backend_id")).toString() == installedBackend;

            QAction *assign = assignMenu->addAction(capabilityName);
            assign->setEnabled(canAssign && !assignedHere);
            connect(assign, &QAction::triggered, this, [this, capabilityId]() {
                assignModelToCapability(capabilityId);
            });

            if (assignedHere) {
                QAction *clear = clearMenu->addAction(capabilityName);
                connect(clear, &QAction::triggered, this, [this, capabilityId]() {
                    clearModelAssignment(capabilityId);
                });
            }
        }
        if (assignMenu->isEmpty()) {
            QAction *none = assignMenu->addAction(tr("Install a compatible model first"));
            none->setEnabled(false);
        }
        if (clearMenu->isEmpty()) {
            QAction *none = clearMenu->addAction(tr("This model is not assigned"));
            none->setEnabled(false);
        }
        }
        menu.exec(catalogTable_->viewport()->mapToGlobal(pos));
    });

    if (api_) {
        connect(api_, &CoreApiClient::requestSucceeded, this, &CatalogPage::handleResponse);
        connect(api_, &CoreApiClient::requestFailed, this, &CatalogPage::handleFailure);
    }
    installPollTimer_ = new QTimer(this);
    installPollTimer_->setInterval(3000);
    connect(installPollTimer_, &QTimer::timeout, this, [this]() {
        if (api_ && isVisible()) {
            api_->getJson(QStringLiteral("advisor/catalog"));
            api_->getJson(QStringLiteral("advisor/matrix"));
            api_->getJson(QStringLiteral("models/assignments"));
            api_->getJson(QStringLiteral("manage/imports"));
            refreshInstalledInventory();
        }
    });
    setExpertMode(false);
}

void CatalogPage::setExpertMode(bool enabled)
{
    if (!catalogTable_) return;
    catalogTable_->setColumnHidden(3, !enabled);
    catalogTable_->setColumnHidden(8, !enabled);
}

void CatalogPage::refresh()
{
    if (!api_) return;
    statusLabel_->setText(tr("Refreshing the model and tool catalog…"));
    api_->getJson(QStringLiteral("advisor/catalog"));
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
            {QStringLiteral("consumer_pipes"), row.consumerPipeLabels.join(QStringLiteral(", "))}
        });
    }
    populateCatalog();
}

void CatalogPage::handleResponse(const QString &endpoint, const QJsonObject &response)
{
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
            populateCatalog();
            return;
        }
        if (response.contains(QStringLiteral("import"))) {
            const QJsonObject imported = response.value(QStringLiteral("import")).toObject();
            statusLabel_->setText(tr("Import queued (%1). Romy is copying and verifying the managed copy; the original remains untouched.")
                .arg(imported.value(QStringLiteral("id")).toString()));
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
        populateTargetPipes();
        if (!modelInventoryBackends_.isEmpty()) rebuildInstalledInventory();
        return;
    }
    if (endpoint == QStringLiteral("models")) {
        modelInventoryBackends_ = response.value(QStringLiteral("backends")).toArray();
        rebuildInstalledInventory();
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
        || endpoint == QStringLiteral("catalog/ollama/search")
        || endpoint.endsWith(QStringLiteral("/cancel"))
        || endpoint.endsWith(QStringLiteral("/models/install"))) {
        statusLabel_->setText(tr("Error (%1): %2").arg(endpoint, message));
        if (endpoint == QStringLiteral("advisor/catalog/install")) {
            QMessageBox::warning(this, tr("Model & Tool Catalog"), message);
        }
    }
}

void CatalogPage::populateCatalog()
{
    const QString previousId = selectedCatalogEntry()
        .value(QStringLiteral("item")).toObject()
        .value(QStringLiteral("id")).toString();
    const QString category = categoryCombo_ ? categoryCombo_->currentData().toString() : QString();
    const QString needle = filterEdit_ ? filterEdit_->text().trimmed().toLower() : QString();

    auto normalize = [](QString value) {
        value = value.trimmed().toLower();
        if (value.startsWith(QStringLiteral("model:"))) value.remove(0, 6);
        if (value.startsWith(QStringLiteral("installed:"))) value.remove(0, 10);
        return value;
    };
    auto findInstalled = [&](const QStringList &ids) -> QJsonObject {
        for (const QJsonValue &value : installedRows_) {
            const QJsonObject installed = value.toObject();
            const QString modelId = normalize(installed.value(QStringLiteral("model_id")).toString());
            for (const QString &id : ids) {
                const QString candidate = normalize(id);
                if (!candidate.isEmpty() && (candidate == modelId
                    || candidate == normalize(modelId + QStringLiteral(":latest"))
                    || normalize(candidate + QStringLiteral(":latest")) == modelId)) {
                    return installed;
                }
            }
        }
        return {};
    };
    auto inferredCategory = [](const QString &name, const QString &family) {
        const QString value = (name + QLatin1Char(' ') + family).toLower();
        if (value.contains(QStringLiteral("embed"))) return QStringLiteral("embeddings");
        if (value.contains(QStringLiteral("vision")) || value.contains(QStringLiteral("vl"))
            || value.contains(QStringLiteral("image"))) return QStringLiteral("vision");
        if (value.contains(QStringLiteral("coder")) || value.contains(QStringLiteral("code"))
            || value.contains(QStringLiteral("devstral"))) return QStringLiteral("code");
        if (value.contains(QStringLiteral("speech")) || value.contains(QStringLiteral("audio"))) return QStringLiteral("speech");
        return QStringLiteral("chat");
    };

    QJsonArray merged;
    QSet<QString> representedInstalled;
    QSet<QString> seenIds;

    for (const QJsonValue &value : catalogItems_) {
        QJsonObject entry = value.toObject();
        const QJsonObject item = entry.value(QStringLiteral("item")).toObject();
        const QStringList ids{
            item.value(QStringLiteral("id")).toString(),
            item.value(QStringLiteral("install_ref")).toString(),
            item.value(QStringLiteral("name")).toString()
        };
        const QJsonObject installed = findInstalled(ids);
        if (!installed.isEmpty()) {
            entry.insert(QStringLiteral("already_installed"), true);
            entry.insert(QStringLiteral("installed_model"), installed);
            representedInstalled.insert(installed.value(QStringLiteral("key")).toString());
        }
        entry.insert(QStringLiteral("source"), QStringLiteral("curated"));
        const QString normalizedId = normalize(item.value(QStringLiteral("id")).toString());
        if (!normalizedId.isEmpty()) seenIds.insert(normalizedId);
        merged.append(entry);
    }

    for (const QJsonValue &value : libraryResults_) {
        const QJsonObject result = value.toObject();
        const QString name = result.value(QStringLiteral("name")).toString();
        const QString normalizedId = normalize(name);
        const QJsonObject installed = findInstalled({name});
        if (installed.isEmpty() && seenIds.contains(normalizedId)) continue;

        const QJsonObject item{
            {QStringLiteral("id"), QStringLiteral("model:") + name},
            {QStringLiteral("install_ref"), QStringLiteral("model:") + name},
            {QStringLiteral("name"), name},
            {QStringLiteral("kind"), QStringLiteral("model")},
            {QStringLiteral("category"), inferredCategory(name, QString())},
            {QStringLiteral("provider"), QStringLiteral("ollama")},
            {QStringLiteral("description"), result.value(QStringLiteral("summary")).toString()},
            {QStringLiteral("weight_bytes"), static_cast<double>(result.value(QStringLiteral("estimated_bytes")).toDouble())},
            {QStringLiteral("auto_installable"), true}
        };
        QJsonObject entry{
            {QStringLiteral("item"), item},
            {QStringLiteral("source"), QStringLiteral("ollama_library")},
            {QStringLiteral("selectable"), result.value(QStringLiteral("supported")).toBool(true)},
            {QStringLiteral("already_installed"), !installed.isEmpty() || result.value(QStringLiteral("already_installed")).toBool()},
            {QStringLiteral("compatibility"), result.value(QStringLiteral("compatibility")).toString()},
            {QStringLiteral("tier_color"), result.value(QStringLiteral("tier_color")).toString()},
            {QStringLiteral("reason"), result.value(QStringLiteral("reason")).toString()},
            {QStringLiteral("library_result"), result}
        };
        if (!installed.isEmpty()) {
            entry.insert(QStringLiteral("installed_model"), installed);
            representedInstalled.insert(installed.value(QStringLiteral("key")).toString());
        }
        merged.append(entry);
        seenIds.insert(normalizedId);
    }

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
            {QStringLiteral("category"), inferredCategory(name, family)},
            {QStringLiteral("provider"), installed.value(QStringLiteral("provider")).toString()},
            {QStringLiteral("weight_bytes"), installed.value(QStringLiteral("size_bytes")).toDouble()},
            {QStringLiteral("description"), tr("Installed model · %1").arg(family)}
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

    // Imported local resources stay in this list with their copy/verification
    // state. A retained source can only be removed after Core verifies its copy.
    for (const QJsonValue &importValue : importRecords_) {
        const QJsonObject imported = importValue.toObject();
        const QString importId = imported.value(QStringLiteral("id")).toString();
        if (importId.isEmpty()) continue;
        const QString sourcePath = imported.value(QStringLiteral("source_path")).toString();
        const QString destinationPath = imported.value(QStringLiteral("destination_path")).toString();
        const QString name = sourcePath.section(QLatin1Char('/'), -1);
        QJsonObject item{
            {QStringLiteral("id"), QStringLiteral("import:") + importId},
            {QStringLiteral("name"), name.isEmpty() ? importId : name},
            {QStringLiteral("kind"), QStringLiteral("Local Import")},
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

    // Compute pipes are first-class rows in this same resource list. Their
    // start/stop actions live in the same row context menu as model install,
    // removal and function assignment.
    for (const QJsonValue &pipeValue : livePipes_) {
        const QJsonObject pipe = pipeValue.toObject();
        const QString backendId = pipe.value(QStringLiteral("backend_id")).toString();
        if (backendId.isEmpty()) continue;
        const QString name = pipe.value(QStringLiteral("display_label")).toString(
            pipe.value(QStringLiteral("name")).toString(backendId));
        QJsonObject item{
            {QStringLiteral("id"), QStringLiteral("runtime:") + backendId},
            {QStringLiteral("name"), name},
            {QStringLiteral("kind"), QStringLiteral("Compute Pipe")},
            {QStringLiteral("category"), QStringLiteral("runtime")},
            {QStringLiteral("provider"), pipe.value(QStringLiteral("provider")).toString()},
            {QStringLiteral("backend_id"), backendId},
            {QStringLiteral("compute_tag"), pipe.value(QStringLiteral("compute_tag")).toString()},
            {QStringLiteral("pipelines"), pipe.value(QStringLiteral("supported_pipelines")).toArray()},
            {QStringLiteral("description"), tr("%1 · %2").arg(
                pipe.value(QStringLiteral("state")).toString(),
                pipe.value(QStringLiteral("compute_tag")).toString())}
        };
        merged.append(QJsonObject{
            {QStringLiteral("item"), item},
            {QStringLiteral("source"), QStringLiteral("runtime")},
            {QStringLiteral("selectable"), false},
            {QStringLiteral("already_installed"), false},
            {QStringLiteral("live_pipe"), pipe},
            {QStringLiteral("reason"), pipe.value(QStringLiteral("state")).toString()}
        });
    }

    visibleItems_ = QJsonArray();
    catalogTable_->setRowCount(0);
    int restoreRow = -1;
    int highlightRow = -1;
    const QString highlight = pendingHighlightId_.trimmed().toLower();

    for (const QJsonValue &value : merged) {
        const QJsonObject entry = value.toObject();
        const QJsonObject item = entry.value(QStringLiteral("item")).toObject();
        const QString itemName = item.value(QStringLiteral("name")).toString();
        const QString provider = item.value(QStringLiteral("provider")).toString();
        const QString itemCategory = item.value(QStringLiteral("category")).toString();
        const QJsonObject installed = entry.value(QStringLiteral("installed_model")).toObject();
        if (!category.isEmpty() && itemCategory != category) continue;

        const QString detail = entry.value(QStringLiteral("reason")).toString();
        const QString installedDetail = installed.isEmpty() ? QString() :
            installed.value(QStringLiteral("provider")).toString() + QStringLiteral(" · ")
            + installed.value(QStringLiteral("consumer_pipes")).toString() + QStringLiteral(" · ")
            + installed.value(QStringLiteral("store_path")).toString();
        const QString haystack = (itemName + QLatin1Char(' ') + provider + QLatin1Char(' ')
            + item.value(QStringLiteral("description")).toString() + QLatin1Char(' ')
            + itemCategory + QLatin1Char(' ') + detail + QLatin1Char(' ') + installedDetail
            + QLatin1Char(' ') + installed.value(QStringLiteral("family")).toString()).toLower();
        if (!needle.isEmpty()) {
            bool matches = true;
            const QStringList tokens = needle.split(QLatin1Char(' '), Qt::SkipEmptyParts);
            for (const QString &token : tokens) {
                if (!haystack.contains(token)) { matches = false; break; }
            }
            if (!matches) continue;
        }

        visibleItems_.append(entry);
        const int row = catalogTable_->rowCount();
        catalogTable_->insertRow(row);

        const bool isRuntime = entry.value(QStringLiteral("source")).toString() == QStringLiteral("runtime");
        const bool isImport = entry.value(QStringLiteral("source")).toString() == QStringLiteral("import");
        const QJsonObject livePipe = entry.value(QStringLiteral("live_pipe")).toObject();
        const bool isInstalled = entry.value(QStringLiteral("already_installed")).toBool();
        const QString installState = entry.value(QStringLiteral("install_state")).toString();
        const bool selectable = entry.value(QStringLiteral("selectable")).toBool();
        const QString tierColor = entry.value(QStringLiteral("tier_color")).toString();
        const double bytes = item.value(QStringLiteral("weight_bytes")).toDouble(
            installed.value(QStringLiteral("size_bytes")).toDouble());
        const QString compatibility = isRuntime
            ? (livePipe.value(QStringLiteral("managed")).toBool() ? tr("Romy-managed") : tr("External · read-only"))
            : isImport ? tr("Local file copy")
            : isInstalled ? tr("Installed") :
                entry.value(QStringLiteral("compatibility")).toString(selectable ? tr("Compatible") : tr("Won't run here"));
        QString bestPipe = isRuntime
            ? item.value(QStringLiteral("compute_tag")).toString()
            : entry.value(QStringLiteral("best_pipe_label")).toString();
        if (isInstalled && !installed.value(QStringLiteral("consumer_pipes")).toString().isEmpty()) {
            bestPipe = installed.value(QStringLiteral("consumer_pipes")).toString();
        }

        auto normalizeModel = [](QString value) {
            value = value.trimmed().toLower();
            if (value.startsWith(QStringLiteral("model:"))) value.remove(0, 6);
            if (value.startsWith(QStringLiteral("installed:"))) value.remove(0, 10);
            if (value.endsWith(QStringLiteral(":latest"))) value.chop(7);
            return value;
        };
        const QString modelRef = !installed.value(QStringLiteral("model_id")).toString().isEmpty()
            ? installed.value(QStringLiteral("model_id")).toString()
            : item.value(QStringLiteral("install_ref")).toString(item.value(QStringLiteral("id")).toString());
        QStringList readyPipelines;
        for (const QJsonValue &pairValue : pipelinePairings_) {
            const QJsonObject pair = pairValue.toObject();
            if (!pair.value(QStringLiteral("suitable")).toBool()) continue;
            if (normalizeModel(pair.value(QStringLiteral("model")).toString()) != normalizeModel(modelRef)) continue;
            const QString pipelineName = pair.value(QStringLiteral("pipeline_name")).toString(
                pair.value(QStringLiteral("pipeline_id")).toString());
            if (!pipelineName.isEmpty() && !readyPipelines.contains(pipelineName)) readyPipelines.append(pipelineName);
        }
        QStringList declaredPipelines;
        for (const QJsonValue &pipelineValue : item.value(QStringLiteral("pipelines")).toArray()) {
            const QString pipelineId = pipelineValue.toString();
            for (const QJsonValue &evalValue : pipelineEvaluations_) {
                const QJsonObject eval = evalValue.toObject();
                const QJsonObject definition = eval.value(QStringLiteral("pipeline")).toObject();
                if (definition.value(QStringLiteral("id")).toString() == pipelineId) {
                    const QString pipelineName = definition.value(QStringLiteral("name")).toString(pipelineId);
                    if (!declaredPipelines.contains(pipelineName)) declaredPipelines.append(pipelineName);
                    break;
                }
            }
        }
        if (isRuntime) {
            declaredPipelines.clear();
            for (const QJsonValue &pipelineValue : item.value(QStringLiteral("pipelines")).toArray()) {
                const QString pipelineId = pipelineValue.toString();
                for (const QJsonValue &evalValue : pipelineEvaluations_) {
                    const QJsonObject definition = evalValue.toObject().value(QStringLiteral("pipeline")).toObject();
                    if (definition.value(QStringLiteral("id")).toString() == pipelineId) {
                        const QString pipelineName = definition.value(QStringLiteral("name")).toString(pipelineId);
                        if (!declaredPipelines.contains(pipelineName)) declaredPipelines.append(pipelineName);
                        break;
                    }
                }
            }
        }
        const QString pipelineText = !readyPipelines.isEmpty()
            ? tr("Ready: %1").arg(readyPipelines.join(QStringLiteral(", ")))
            : !declaredPipelines.isEmpty()
                ? tr("Supports: %1").arg(declaredPipelines.join(QStringLiteral(", ")))
                : tr("No verified pipeline fit yet");

        QStringList assignedFunctions;
        const QString installedBackend = installed.value(QStringLiteral("delete_backend_id")).toString();
        for (const QJsonValue &capValue : functionCapabilities_) {
            const QJsonObject cap = capValue.toObject();
            const QString capabilityId = cap.value(QStringLiteral("id")).toString();
            const QJsonObject assignment = assignments_.value(capabilityId).toObject();
            if (normalizeModel(assignment.value(QStringLiteral("model")).toString())
                != normalizeModel(installed.value(QStringLiteral("model_id")).toString())) continue;
            const QString assignedBackend = assignment.value(QStringLiteral("backend_id")).toString();
            if (!installedBackend.isEmpty() && !assignedBackend.isEmpty()
                && assignedBackend != installedBackend) continue;
            assignedFunctions.append(cap.value(QStringLiteral("name")).toString(capabilityId));
        }

        QString status;
        if (isImport) {
            const QString importStatus = entry.value(QStringLiteral("import_record")).toObject()
                .value(QStringLiteral("status")).toString();
            status = importStatus == QStringLiteral("verified_retained")
                ? tr("Verified · source retained")
                : importStatus == QStringLiteral("queued") || importStatus == QStringLiteral("copying")
                    || importStatus == QStringLiteral("verifying")
                    ? tr("Importing · %1").arg(importStatus)
                    : tr("Import · %1").arg(importStatus);
        } else if (isRuntime) {
            const QString runtimeState = livePipe.value(QStringLiteral("state")).toString();
            status = !livePipe.value(QStringLiteral("enabled")).toBool()
                ? tr("Disabled")
                : runtimeState == QStringLiteral("running") ? tr("Running")
                : runtimeState == QStringLiteral("external") ? tr("External")
                : tr("Stopped");
        } else if (isInstalled) {
            status = installed.value(QStringLiteral("can_delete")).toBool()
                ? tr("Installed · managed") : tr("Installed · protected");
        } else if (installState == QStringLiteral("installing")) {
            const int percent = qRound(entry.value(QStringLiteral("install_progress")).toDouble());
            status = percent > 0 ? tr("Downloading · %1%").arg(percent) : tr("Downloading");
        } else if (installState == QStringLiteral("cancelling")) {
            status = tr("Cancelling");
        } else if (installState == QStringLiteral("failed")) {
            status = tr("Failed · retry available");
        } else {
            status = selectable ? tr("Available") : tr("Not compatible with detected hardware");
        }
        QString reason = isImport
            ? item.value(QStringLiteral("description")).toString() + QStringLiteral(" · ")
                + entry.value(QStringLiteral("reason")).toString()
            : isRuntime ? item.value(QStringLiteral("description")).toString()
            : detail;
        if (isInstalled) {
            reason = installed.value(QStringLiteral("family")).toString();
            if (!installed.value(QStringLiteral("store_path")).toString().isEmpty()) {
                reason += QStringLiteral(" · ") + installed.value(QStringLiteral("store_path")).toString();
            }
            const QString installMessage = entry.value(QStringLiteral("install_message")).toString();
            if (!installMessage.isEmpty()) reason += QStringLiteral(" · ") + installMessage;
        }

        QList<QTableWidgetItem *> cells{
            roItem(itemName),
            roItem(pipelineText),
            roItem(assignedFunctions.isEmpty() ? tr("—") : assignedFunctions.join(QStringLiteral(", "))),
            roItem(provider),
            roItem(fmtSize(bytes)),
            roItem(compatibility),
            roItem(bestPipe.isEmpty() ? tr("—") : bestPipe),
            roItem(status),
            roItem(reason)
        };
        for (int col = 0; col < cells.size(); ++col) {
            if (!isRuntime && !isInstalled && (!selectable || tierColor == QStringLiteral("red"))) {
                cells[col]->setForeground(QBrush(QColor(col == 5 ? QStringLiteral("#f87171") : QStringLiteral("#64748b"))));
            } else if (!isRuntime && !isInstalled && tierColor == QStringLiteral("green") && col == 5) {
                cells[col]->setForeground(QBrush(QColor(QStringLiteral("#34d399"))));
            } else if (!isRuntime && !isInstalled && tierColor == QStringLiteral("orange") && col == 5) {
                cells[col]->setForeground(QBrush(QColor(QStringLiteral("#fb923c"))));
            }
            if (col == 7) {
                if (isRuntime) {
                    cells[col]->setForeground(QBrush(QColor(
                        status == tr("Running") ? QStringLiteral("#34d399")
                                                : QStringLiteral("#fbbf24"))));
                }
                if (isInstalled) cells[col]->setForeground(QBrush(QColor(QStringLiteral("#38bdf8"))));
                else if (installState == QStringLiteral("installing") || installState == QStringLiteral("cancelling"))
                    cells[col]->setForeground(QBrush(QColor(QStringLiteral("#fbbf24"))));
                else if (installState == QStringLiteral("failed"))
                    cells[col]->setForeground(QBrush(QColor(QStringLiteral("#f87171"))));
            }
            cells[col]->setToolTip(reason);
            catalogTable_->setItem(row, col, cells[col]);
        }

        if (item.value(QStringLiteral("id")).toString() == previousId) restoreRow = row;
        const QString id = item.value(QStringLiteral("id")).toString().toLower();
        const QString installRef = item.value(QStringLiteral("install_ref")).toString().toLower();
        if (!highlight.isEmpty() && (id == highlight || installRef == highlight
            || id == highlight + QStringLiteral(":latest")
            || QStringLiteral("model:") + installRef == highlight)) {
            highlightRow = row;
        }
    }

    if (highlightRow >= 0 && highlightRow < catalogTable_->rowCount()) {
        catalogTable_->selectRow(highlightRow);
        if (auto *item = catalogTable_->item(highlightRow, 0))
            catalogTable_->scrollToItem(item, QAbstractItemView::PositionAtCenter);
        pendingHighlightId_.clear();
    } else if (restoreRow >= 0 && restoreRow < catalogTable_->rowCount()) {
        catalogTable_->selectRow(restoreRow);
    }
    updateActionButtons();
}

QJsonObject CatalogPage::selectedCatalogEntry() const
{
    if (!catalogTable_ || catalogTable_->currentRow() < 0) return {};
    const int row = catalogTable_->currentRow();
    return row >= 0 && row < visibleItems_.size() ? visibleItems_.at(row).toObject() : QJsonObject{};
}

void CatalogPage::updateActionButtons()
{
    const QJsonObject entry = selectedCatalogEntry();
    if (entry.isEmpty()) {
        statusLabel_->setText(tr("Right-click any resource for the actions available to it."));
        return;
    }
    const QJsonObject item = entry.value(QStringLiteral("item")).toObject();
    const QString name = item.value(QStringLiteral("name")).toString();
    const QString source = entry.value(QStringLiteral("source")).toString();
    const QString state = entry.value(QStringLiteral("install_state")).toString();
    if (source == QStringLiteral("import")) {
        const QString importState = entry.value(QStringLiteral("import_record")).toObject()
            .value(QStringLiteral("status")).toString();
        statusLabel_->setText(tr("%1 · %2. Right-click for the original-source action.")
            .arg(name, importState));
    } else if (source == QStringLiteral("runtime")) {
        const QJsonObject pipe = entry.value(QStringLiteral("live_pipe")).toObject();
        statusLabel_->setText(tr("%1 · %2. Right-click the row to start or stop this Romy-managed compute pipe.")
            .arg(name, pipe.value(QStringLiteral("state")).toString()));
        if (!pipe.value(QStringLiteral("managed")).toBool()) {
            statusLabel_->setText(tr("%1 is externally managed and is read-only in Romy.")
                .arg(name));
        }
    } else if (state == QStringLiteral("installing") || state == QStringLiteral("cancelling")) {
        statusLabel_->setText(tr("%1 · %2. Right-click to cancel or inspect available actions.")
                                  .arg(name, state));
    } else if (entry.value(QStringLiteral("already_installed")).toBool()) {
        const QJsonObject installed = entry.value(QStringLiteral("installed_model")).toObject();
        statusLabel_->setText(tr("%1 is installed. Right-click to assign it to a Romy function or uninstall it.")
                                  .arg(name));
        if (!installed.value(QStringLiteral("can_delete")).toBool()) {
            statusLabel_->setText(tr("%1 is installed and protected by its provider or active use.")
                                      .arg(name));
        }
    } else {
        statusLabel_->setText(entry.value(QStringLiteral("selectable")).toBool()
            ? tr("%1 is available. Right-click to install it and then assign its functions.").arg(name)
            : tr("%1 does not currently fit detected hardware: %2")
                .arg(name, entry.value(QStringLiteral("reason")).toString()));
    }
}

void CatalogPage::cancelSelectedDownload()
{
    if (!api_) {
        return;
    }
    const QJsonObject entry = selectedCatalogEntry();
    const QString jobId = entry.value(QStringLiteral("install_job_id")).toString();
    const QString name = entry.value(QStringLiteral("item")).toObject().value(QStringLiteral("name")).toString();
    if (jobId.isEmpty()) {
        return;
    }
    const auto ans = QMessageBox::question(
        this,
        tr("Cancel Active Download"),
        tr("Stop downloading %1 right now?\n\nPartial download files will be cleaned up safely.").arg(name),
        QMessageBox::Yes | QMessageBox::No,
        QMessageBox::Yes);
    if (ans != QMessageBox::Yes) {
        return;
    }
    statusLabel_->setText(tr("Cancelling download for %1…").arg(name));
    api_->postJson(QStringLiteral("jobs/") + jobId + QStringLiteral("/cancel"), {});
}

void CatalogPage::openLocalImportDialog()
{
    if (localImportDialog_) {
        localImportDialog_->raise();
        localImportDialog_->activateWindow();
        return;
    }

    localImportDialog_ = new QDialog(this);
    localImportDialog_->setWindowTitle(tr("Import a local model into Romy"));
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
            tr("Copy and verify this file in Romy's managed store?\n\nSource (left untouched): %1\nManaged copy: %2")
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
    const QString backendId = installed.value(QStringLiteral("delete_backend_id")).toString();
    const QString modelId = installed.value(QStringLiteral("model_id")).toString();
    if (backendId.isEmpty() || modelId.isEmpty()) {
        QMessageBox::warning(this, tr("Cannot assign model"),
            tr("Core did not report a managed compute pipe and model identifier for this installation."));
        return;
    }

    api_->putJson(QStringLiteral("models/assignments/")
                      + QString::fromUtf8(QUrl::toPercentEncoding(capabilityId)),
                  QJsonObject{
                      {QStringLiteral("backend_id"), backendId},
                      {QStringLiteral("model"), modelId}
                  });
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
    if (assignment.value(QStringLiteral("model")).toString().compare(
            installed.value(QStringLiteral("model_id")).toString(), Qt::CaseInsensitive) != 0) return;

    const QString capabilityName = [&]() {
        for (const QJsonValue &value : functionCapabilities_) {
            const QJsonObject capability = value.toObject();
            if (capability.value(QStringLiteral("id")).toString() == capabilityId)
                return capability.value(QStringLiteral("name")).toString(capabilityId);
        }
        return capabilityId;
    }();
    if (QMessageBox::question(this, tr("Remove function assignment"),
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
    const QString source = entry.value(QStringLiteral("source")).toString();
    const QString name = item.value(QStringLiteral("name")).toString().trimmed();
    QString backendId = requestedBackendId.trimmed();
    if (backendId.isEmpty()) backendId = entry.value(QStringLiteral("best_pipe_id")).toString();
    if (name.isEmpty()) return;

    const auto answer = QMessageBox::question(
        this,
        tr("Install %1").arg(name),
        tr("Add %1 to Romy's managed model/tool inventory?\n\n%2\n\nRomy will download, verify, and register it. Existing assignments will not be changed.")
            .arg(name, entry.value(QStringLiteral("reason")).toString()),
        QMessageBox::Yes | QMessageBox::Cancel,
        QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) return;

    QJsonObject payload{{QStringLiteral("approved"), true}};
    if (source == QStringLiteral("ollama_library")) {
        const QJsonObject result = entry.value(QStringLiteral("library_result")).toObject();
        payload.insert(QStringLiteral("item_id"), QStringLiteral("model:") + name);
        payload.insert(QStringLiteral("summary_hint"), result.value(QStringLiteral("summary")).toString());
        payload.insert(QStringLiteral("estimated_bytes"), result.value(QStringLiteral("estimated_bytes")).toDouble());
    } else {
        payload.insert(QStringLiteral("item_id"), item.value(QStringLiteral("id")).toString());
    }
    if (!backendId.isEmpty() && item.value(QStringLiteral("provider")).toString() == QStringLiteral("ollama")) {
        payload.insert(QStringLiteral("backend_id"), backendId);
    }

    pendingHighlightId_ = source == QStringLiteral("ollama_library")
        ? QStringLiteral("model:") + name.toLower()
        : item.value(QStringLiteral("id")).toString().toLower();
    statusLabel_->setText(tr("Starting install for %1…").arg(name));
    api_->postJson(QStringLiteral("advisor/catalog/install"), payload);
}

void CatalogPage::uninstallSelectedModel()
{
    if (!api_) return;
    const QJsonObject entry = selectedCatalogEntry();
    const QJsonObject item = entry.value(QStringLiteral("item")).toObject();
    const QJsonObject installed = entry.value(QStringLiteral("installed_model")).toObject();
    if (!entry.value(QStringLiteral("already_installed")).toBool()
        || !installed.value(QStringLiteral("can_delete")).toBool()) return;

    const QString model = installed.value(QStringLiteral("model_id")).toString();
    const QString backendId = installed.value(QStringLiteral("delete_backend_id")).toString();
    if (model.isEmpty() || backendId.isEmpty()) return;

    const auto answer = QMessageBox::warning(
        this,
        tr("Uninstall %1").arg(item.value(QStringLiteral("name")).toString(model)),
        tr("Remove %1 from Romy's managed model store?\n\nProvider: %2\nUsed by: %3\nStore: %4\n\nRomy Core will refuse removal while the model is loaded or assigned to a capability.")
            .arg(model,
                 installed.value(QStringLiteral("provider")).toString(),
                 installed.value(QStringLiteral("consumer_pipes")).toString(),
                 installed.value(QStringLiteral("store_path")).toString()),
        QMessageBox::Yes | QMessageBox::Cancel,
        QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) return;

    pendingDeleteBackendId_ = backendId;
    pendingDeleteModelId_ = model;
    statusLabel_->setText(tr("Uninstalling %1…").arg(model));
    api_->postJson(QStringLiteral("backends/") + backendId + QStringLiteral("/models/delete"),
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
