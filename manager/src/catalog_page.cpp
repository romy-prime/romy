#include "catalog_page.h"

#include <QAbstractItemView>
#include <QBrush>
#include <QColor>
#include <QComboBox>
#include <QDialog>
#include <QDialogButtonBox>
#include <QGroupBox>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QSplitter>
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
    layout->setSpacing(12);

    hardwareBanner_ = new QLabel(
        tr("Green runs on all compute pipes · Orange runs on specific pipe(s) · Red won't run on your hardware."),
        this);
    hardwareBanner_->setObjectName(QStringLiteral("pageSubtitle"));
    hardwareBanner_->setWordWrap(true);
    layout->addWidget(hardwareBanner_);

    // Filter & Target Bar
    auto *controls = new QHBoxLayout;
    categoryCombo_ = new QComboBox(this);
    categoryCombo_->addItem(tr("All categories"), QString());
    categoryCombo_->addItem(tr("Starter Coach"), QStringLiteral("coach"));
    categoryCombo_->addItem(tr("General Chat"), QStringLiteral("chat"));
    categoryCombo_->addItem(tr("Coding"), QStringLiteral("code"));
    categoryCombo_->addItem(tr("Image Generation"), QStringLiteral("image"));
    categoryCombo_->addItem(tr("Embeddings (Knowledge)"), QStringLiteral("embeddings"));
    categoryCombo_->addItem(tr("Speech (STT / TTS)"), QStringLiteral("speech"));
    categoryCombo_->addItem(tr("Runtimes & Engines"), QStringLiteral("runtime"));

    filterEdit_ = new QLineEdit(this);
    filterEdit_->setClearButtonEnabled(true);
    filterEdit_->setPlaceholderText(tr("Filter by name, provider, or pipeline…"));

    targetPipeLabel_ = new QLabel(tr("Install via pipe:"), this);
    targetPipeCombo_ = new QComboBox(this);
    auto *refreshBtn = new QPushButton(tr("Refresh"), this);

    controls->addWidget(new QLabel(tr("Category:"), this));
    controls->addWidget(categoryCombo_);
    controls->addWidget(filterEdit_, 1);
    controls->addWidget(targetPipeLabel_);
    controls->addWidget(targetPipeCombo_);
    controls->addWidget(refreshBtn);
    layout->addLayout(controls);

    // Resizable vertical splitter between Curated Catalog (top) and Ollama Library Search (bottom)
    splitter_ = new QSplitter(Qt::Vertical, this);
    splitter_->setChildrenCollapsible(true);
    splitter_->setHandleWidth(6);

    // Hardware-Gated Curated Sources Catalog
    auto *catGroup = new QGroupBox(tr("Hardware-Gated Sources Catalog (Models, Apps && Tools)"), splitter_);
    auto *catLayout = new QVBoxLayout(catGroup);

    catalogTable_ = new QTableWidget(catGroup);
    initCatalogTable(catalogTable_, {
        tr("Name"), tr("Kind"), tr("Category"), tr("Size"),
        tr("Compatibility"), tr("Best Pipe"), tr("Safe Context"), tr("Status"), tr("Hardware Fit & Reason")
    });
    catalogTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(6, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(7, QHeaderView::ResizeToContents);
    catalogTable_->horizontalHeader()->setSectionResizeMode(8, QHeaderView::Stretch);

    auto *catActions = new QHBoxLayout;
    installCatalogButton_ = new QPushButton(tr("Install Selected Compatible Item…"), catGroup);
    installCatalogButton_->setEnabled(false);
    cancelDownloadButton_ = new QPushButton(tr("Cancel Download"), catGroup);
    cancelDownloadButton_->setEnabled(false);
    cancelDownloadButton_->setVisible(false);
    manageInstalledButton_ = new QPushButton(tr("Manage Installed…"), catGroup);
    manageInstalledButton_->setToolTip(tr("Open deduplicated Installed Models inventory to filter and bulk-remove models."));
    coachReviewButton_ = new QPushButton(tr("Review Installed Models with Coach…"), catGroup);
    coachReviewButton_->setObjectName(QStringLiteral("primaryBtn"));
    coachReviewButton_->setToolTip(tr("Have Coach inspect your installed models for overlaps, trim opportunities, and workflow breakdowns."));
    catActions->addWidget(installCatalogButton_);
    catActions->addWidget(cancelDownloadButton_);
    catActions->addStretch(1);
    catActions->addWidget(manageInstalledButton_);
    catActions->addWidget(coachReviewButton_);

    catLayout->addWidget(catalogTable_, 1);
    catLayout->addLayout(catActions);

    // Live Ollama Library Search
    auto *libGroup = new QGroupBox(tr("Browse Ollama Library (Popular Models · Hardware-Gated)"), splitter_);
    auto *libLayout = new QVBoxLayout(libGroup);
    auto *searchRow = new QHBoxLayout;
    librarySearchEdit_ = new QLineEdit(libGroup);
    librarySearchEdit_->setClearButtonEnabled(true);
    librarySearchEdit_->setPlaceholderText(tr("Filter Ollama Library (e.g. qwen3, qwen3-coder, devstral)… Leave blank to browse popular models."));
    auto *searchBtn = new QPushButton(tr("Search"), libGroup);
    installLibraryButton_ = new QPushButton(tr("Download Selected Result…"), libGroup);
    installLibraryButton_->setEnabled(false);
    searchRow->addWidget(librarySearchEdit_, 1);
    searchRow->addWidget(searchBtn);
    searchRow->addWidget(installLibraryButton_);
    libLayout->addLayout(searchRow);

    libraryTable_ = new QTableWidget(libGroup);
    initCatalogTable(libraryTable_, {tr("Model"), tr("Est. Size"), tr("Compatibility"), tr("Hardware Fit"), tr("Summary")});
    libraryTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    libraryTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    libraryTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    libraryTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    libraryTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::Stretch);
    libLayout->addWidget(libraryTable_, 1);

    splitter_->addWidget(catGroup);
    splitter_->addWidget(libGroup);
    splitter_->setStretchFactor(0, 3);
    splitter_->setStretchFactor(1, 2);
    splitter_->setSizes({420, 260});
    if (auto *handle = splitter_->handle(1)) {
        handle->setToolTip(tr("Drag up or down to resize or roll up either list"));
    }
    layout->addWidget(splitter_, 1);

    statusLabel_ = new QLabel(tr("Ready"), this);
    statusLabel_->setWordWrap(true);
    layout->addWidget(statusLabel_);

    connect(refreshBtn, &QPushButton::clicked, this, &CatalogPage::refresh);
    connect(categoryCombo_, qOverload<int>(&QComboBox::currentIndexChanged),
            this, [this](int) { populateCatalog(); });
    connect(filterEdit_, &QLineEdit::textChanged, this, [this](const QString &) { populateCatalog(); });
    connect(catalogTable_, &QTableWidget::itemSelectionChanged, this, &CatalogPage::updateActionButtons);
    connect(installCatalogButton_, &QPushButton::clicked, this, &CatalogPage::installSelectedItem);
    connect(cancelDownloadButton_, &QPushButton::clicked, this, &CatalogPage::cancelSelectedDownload);
    connect(manageInstalledButton_, &QPushButton::clicked, this, &CatalogPage::openInstalledModelsRequested);
    connect(coachReviewButton_, &QPushButton::clicked, this, &CatalogPage::requestCoachReview);
    connect(searchBtn, &QPushButton::clicked, this, &CatalogPage::searchOllamaLibrary);
    connect(librarySearchEdit_, &QLineEdit::returnPressed, this, &CatalogPage::searchOllamaLibrary);
    connect(libraryTable_, &QTableWidget::itemSelectionChanged, this, &CatalogPage::updateLibraryButtons);
    connect(installLibraryButton_, &QPushButton::clicked, this, &CatalogPage::installLibrarySelection);

    if (api_) {
        connect(api_, &CoreApiClient::requestSucceeded, this, &CatalogPage::handleResponse);
        connect(api_, &CoreApiClient::requestFailed, this, &CatalogPage::handleFailure);
    }
    installPollTimer_ = new QTimer(this);
    installPollTimer_->setInterval(3000);
    connect(installPollTimer_, &QTimer::timeout, this, [this]() {
        if (api_ && isVisible()) {
            api_->getJson(QStringLiteral("advisor/catalog"));
        }
    });
    setExpertMode(false);
}

void CatalogPage::setExpertMode(bool enabled)
{
    if (targetPipeLabel_) {
        targetPipeLabel_->setVisible(enabled);
    }
    if (targetPipeCombo_) {
        targetPipeCombo_->setVisible(enabled);
    }
    if (catalogTable_) {
        // In Everyday Mode keep only Name, Category, Size, Compatibility, Status, and Reason.
        catalogTable_->setColumnHidden(1, !enabled); // Kind
        catalogTable_->setColumnHidden(5, !enabled); // Best Pipe
        catalogTable_->setColumnHidden(6, !enabled); // Safe Context
    }
}

void CatalogPage::refresh()
{
    if (!api_) {
        return;
    }
    statusLabel_->setText(tr("Evaluating Sources Catalog against your detected hardware…"));
    api_->getJson(QStringLiteral("advisor/catalog"));
    api_->getJson(QStringLiteral("advisor/setup"));
    // Load a useful default model list immediately. Search remains an optional
    // filter rather than being required to make the lower catalogue visible.
    searchOllamaLibrary();
}

void CatalogPage::handleResponse(const QString &endpoint, const QJsonObject &response)
{
    if (endpoint == QStringLiteral("advisor/catalog")) {
        const QJsonObject cat = response.value(QStringLiteral("catalog")).toObject();
        hardwareProfile_ = cat.value(QStringLiteral("hardware_profile")).toObject();
        catalogItems_ = cat.value(QStringLiteral("items")).toArray();
        const int sel = cat.value(QStringLiteral("selectable_count")).toInt();
        const int inc = cat.value(QStringLiteral("incompatible_count")).toInt();
        hardwareBanner_->setText(
            tr("Software Center for %1: %2 ready to install (Green = all pipes, Orange = specific pipe(s)) · "
               "%3 incompatible shown in Red at the bottom.")
                .arg(hardwareProfile_.value(QStringLiteral("tier_label")).toString(tr("your hardware")))
                .arg(sel)
                .arg(inc));
        populateCatalog();
        bool anyInstalling = false;
        for (const QJsonValue &v : catalogItems_) {
            const QString st = v.toObject().value(QStringLiteral("install_state")).toString();
            if (st == QStringLiteral("installing") || st == QStringLiteral("cancelling")) {
                anyInstalling = true;
                break;
            }
        }
        if (cancelDownloadButton_) {
            cancelDownloadButton_->setVisible(anyInstalling);
        }
        if (installPollTimer_) {
            if (anyInstalling && !installPollTimer_->isActive()) {
                installPollTimer_->start();
            } else if (!anyInstalling && installPollTimer_->isActive()) {
                installPollTimer_->stop();
            }
        }
        statusLabel_->setText(anyInstalling
            ? tr("Installation in progress — updating live automatically…")
            : tr("Software Center ready."));
        return;
    }

    if (endpoint == QStringLiteral("advisor/setup")) {
        const QJsonObject setup = response.value(QStringLiteral("setup")).toObject();
        livePipes_ = setup.value(QStringLiteral("live_pipes")).toArray();
        populateTargetPipes();
        return;
    }

    if (endpoint == QStringLiteral("catalog/ollama/search")) {
        libraryResults_ = response.value(QStringLiteral("results")).toArray();
        libraryTable_->setRowCount(libraryResults_.size());
        int supportedCount = 0;
        for (int row = 0; row < libraryResults_.size(); ++row) {
            const QJsonObject r = libraryResults_.at(row).toObject();
            const bool supported = r.value(QStringLiteral("supported")).toBool(true);
            const QString tierColor = r.value(QStringLiteral("tier_color")).toString();
            const double estBytes = r.value(QStringLiteral("estimated_bytes")).toDouble();
            const QString paramLbl = r.value(QStringLiteral("param_label")).toString();
            QString sizeText = fmtSize(estBytes);
            if (!paramLbl.isEmpty()) {
                sizeText = QStringLiteral("%1 (%2)").arg(sizeText, paramLbl);
            }
            QString compatText = QStringLiteral("● ") + r.value(QStringLiteral("compatibility")).toString(
                supported ? tr("Compatible") : tr("Won't run here"));
            if (r.value(QStringLiteral("already_installed")).toBool()) {
                compatText += tr(" (Installed)");
            }
            if (supported) {
                ++supportedCount;
            }

            QList<QTableWidgetItem *> cols = {
                roItem(r.value(QStringLiteral("name")).toString()),
                roItem(sizeText),
                roItem(compatText),
                roItem(r.value(QStringLiteral("reason")).toString()),
                roItem(r.value(QStringLiteral("summary")).toString()),
            };
            for (int c = 0; c < cols.size(); ++c) {
                if (!supported || tierColor == QStringLiteral("red")) {
                    cols[c]->setForeground(QBrush(QColor(c == 2 ? QStringLiteral("#f87171") : QStringLiteral("#64748b"))));
                } else if (tierColor == QStringLiteral("green")) {
                    if (c == 2) cols[c]->setForeground(QBrush(QColor(QStringLiteral("#34d399"))));
                } else if (tierColor == QStringLiteral("orange")) {
                    if (c == 2) cols[c]->setForeground(QBrush(QColor(QStringLiteral("#fb923c"))));
                }
                libraryTable_->setItem(row, c, cols[c]);
            }
        }
        updateLibraryButtons();
        const QString query = librarySearchEdit_->text().trimmed();
        statusLabel_->setText(query.isEmpty()
            ? tr("Loaded %1 popular Ollama models: %2 compatible with your hardware, %3 incompatible (blocked before download).")
                .arg(libraryResults_.size())
                .arg(supportedCount)
                .arg(libraryResults_.size() - supportedCount)
            : tr("Found %1 Ollama Library result(s): %2 compatible with your hardware, %3 incompatible (blocked before download).")
                .arg(libraryResults_.size())
                .arg(supportedCount)
                .arg(libraryResults_.size() - supportedCount));
        return;
    }

    if (endpoint.startsWith(QStringLiteral("jobs/")) && endpoint.endsWith(QStringLiteral("/cancel"))) {
        statusLabel_->setText(tr("Cancellation requested — stopping active download…"));
        if (installPollTimer_ && !installPollTimer_->isActive()) {
            installPollTimer_->start();
        }
        refresh();
        return;
    }

    if (endpoint == QStringLiteral("advisor/review")) {
        coachReviewButton_->setEnabled(true);
        coachReviewButton_->setText(tr("Review Installed Models with Coach…"));
        statusLabel_->setText(tr("Coach review ready."));
        showCoachReviewDialog(response.value(QStringLiteral("review")).toObject());
        return;
    }

    if (endpoint == QStringLiteral("advisor/catalog/uninstall")) {
        if (reviewUninstallTotal_ > 0) {
            ++reviewUninstallDone_;
            dispatchNextReviewUninstall();
            return;
        }
        statusLabel_->setText(response.value(QStringLiteral("message")).toString(tr("Model removed from store.")));
        refresh();
        if (reopenReviewAfterUninstall_) {
            reopenReviewAfterUninstall_ = false;
            requestCoachReview();
        }
        return;
    }

    if (endpoint == QStringLiteral("advisor/catalog/install") || endpoint.endsWith(QStringLiteral("/models/install"))) {
        const QJsonObject job = response.value(QStringLiteral("job")).toObject();
        const QString msg = job.value(QStringLiteral("message")).toString();
        const QString st = job.value(QStringLiteral("status")).toString();
        const QString jobModel = job.value(QStringLiteral("model")).toString().trimmed().toLower();
        if (pendingHighlightId_.isEmpty() && !jobModel.isEmpty()) {
            pendingHighlightId_ = jobModel.contains(QLatin1Char(':')) && (jobModel.startsWith(QStringLiteral("model:")) || jobModel.startsWith(QStringLiteral("runtime:")))
                ? jobModel
                : (QStringLiteral("model:") + jobModel);
        }
        statusLabel_->setText(
            tr("Install started (%1 — %2): %3")
                .arg(job.value(QStringLiteral("name")).toString(job.value(QStringLiteral("id")).toString()),
                     st, msg));
        if (installPollTimer_ && !installPollTimer_->isActive()) {
            installPollTimer_->start();
        }
        refresh();
    }
}

void CatalogPage::handleFailure(const QString &endpoint, const QString &message)
{
    if (endpoint == QStringLiteral("advisor/review")) {
        coachReviewButton_->setEnabled(true);
        coachReviewButton_->setText(tr("Review Installed Models with Coach…"));
    }
    if (endpoint == QStringLiteral("advisor/catalog/uninstall") && reviewUninstallTotal_ > 0) {
        reviewUninstallErrors_.append(message);
        ++reviewUninstallDone_;
        dispatchNextReviewUninstall();
        return;
    }
    if (endpoint == QStringLiteral("advisor/catalog")
        || endpoint == QStringLiteral("advisor/catalog/install")
        || endpoint == QStringLiteral("advisor/catalog/uninstall")
        || endpoint == QStringLiteral("advisor/review")
        || endpoint == QStringLiteral("catalog/ollama/search")
        || endpoint.endsWith(QStringLiteral("/cancel"))
        || endpoint.endsWith(QStringLiteral("/models/install"))) {
        statusLabel_->setText(tr("Error (%1): %2").arg(endpoint, message));
        if (endpoint == QStringLiteral("advisor/catalog/install") || endpoint == QStringLiteral("advisor/catalog/uninstall")) {
            QMessageBox::warning(this, tr("Software Center"), message);
        }
    }
}

void CatalogPage::populateTargetPipes()
{
    const QString prev = targetPipeCombo_->currentData().toString();
    targetPipeCombo_->clear();
    for (const QJsonValue &v : livePipes_) {
        const QJsonObject p = v.toObject();
        if (!p.value(QStringLiteral("managed")).toBool() || !p.value(QStringLiteral("enabled")).toBool()) {
            continue;
        }
        if (p.value(QStringLiteral("provider")).toString() != QStringLiteral("ollama")) {
            continue;
        }
        targetPipeCombo_->addItem(
            p.value(QStringLiteral("display_label")).toString(p.value(QStringLiteral("name")).toString()),
            p.value(QStringLiteral("backend_id")).toString());
    }
    const int idx = targetPipeCombo_->findData(prev);
    if (idx >= 0) {
        targetPipeCombo_->setCurrentIndex(idx);
    }
    updateActionButtons();
}

void CatalogPage::populateCatalog()
{
    const QString prevSelectedId = selectedCatalogEntry()
        .value(QStringLiteral("item")).toObject()
        .value(QStringLiteral("id")).toString();
    const QString catFilter = categoryCombo_->currentData().toString();
    const QString needle = filterEdit_->text().trimmed().toLower();
    visibleItems_ = QJsonArray();
    catalogTable_->setRowCount(0);
    int restoreRow = -1;
    int highlightRow = -1;
    const QString highlightNorm = pendingHighlightId_.trimmed().toLower();

    for (const QJsonValue &v : catalogItems_) {
        const QJsonObject entry = v.toObject();
        const QJsonObject item = entry.value(QStringLiteral("item")).toObject();
        if (!catFilter.isEmpty() && item.value(QStringLiteral("category")).toString() != catFilter) {
            continue;
        }
        if (!needle.isEmpty()) {
            const QString hay = (item.value(QStringLiteral("name")).toString() + QLatin1Char(' ')
                                 + item.value(QStringLiteral("provider")).toString() + QLatin1Char(' ')
                                 + item.value(QStringLiteral("description")).toString() + QLatin1Char(' ')
                                 + entry.value(QStringLiteral("reason")).toString()).toLower();
            if (!hay.contains(needle)) {
                continue;
            }
        }

        visibleItems_.append(entry);
        const int row = catalogTable_->rowCount();
        catalogTable_->insertRow(row);

        const bool selectable = entry.value(QStringLiteral("selectable")).toBool();
        const bool installed = entry.value(QStringLiteral("already_installed")).toBool();
        const QString installState = entry.value(QStringLiteral("install_state")).toString();
        const double installPct = entry.value(QStringLiteral("install_progress")).toDouble();
        const QString installMsg = entry.value(QStringLiteral("install_message")).toString();
        const QString compat = entry.value(QStringLiteral("compatibility")).toString();
        const QString tierColor = entry.value(QStringLiteral("tier_color")).toString(
            !selectable ? QStringLiteral("red")
                        : (compat == QStringLiteral("constrained") ? QStringLiteral("orange") : QStringLiteral("green")));
        const int compatPipes = entry.value(QStringLiteral("compatible_pipes_count")).toInt();
        const int totalPipes = entry.value(QStringLiteral("total_pipes_count")).toInt();
        const int ctx = entry.value(QStringLiteral("recommended_context")).toInt();

        const QString itemIdLow = item.value(QStringLiteral("id")).toString().toLower();
        const QString itemRefLow = item.value(QStringLiteral("install_ref")).toString().toLower();
        if (!prevSelectedId.isEmpty() && item.value(QStringLiteral("id")).toString() == prevSelectedId) {
            restoreRow = row;
        }
        if (!highlightNorm.isEmpty()
            && (itemIdLow == highlightNorm
                || itemIdLow == highlightNorm + QStringLiteral(":latest")
                || (QStringLiteral("model:") + itemRefLow) == highlightNorm
                || itemRefLow == highlightNorm)) {
            highlightRow = row;
        }

        QString compatBadge;
        if (tierColor == QStringLiteral("green")) {
            compatBadge = (totalPipes > 1)
                ? tr("● All %1 pipes").arg(totalPipes)
                : tr("● Ready");
        } else if (tierColor == QStringLiteral("orange")) {
            compatBadge = (totalPipes > 1)
                ? tr("● %1 of %2 pipes").arg(compatPipes).arg(totalPipes)
                : tr("● Tight fit");
        } else {
            compatBadge = tr("● Won't run here");
        }

        QString statusText;
        QString reasonText = entry.value(QStringLiteral("reason")).toString();
        if (installed || installState == QStringLiteral("installed")) {
            statusText = tr("Installed");
        } else if (installState == QStringLiteral("installing")) {
            statusText = installPct > 0.5
                ? tr("Installing… %1%").arg(qRound(installPct))
                : tr("Installing…");
            if (!installMsg.isEmpty()) {
                reasonText = installMsg;
            }
        } else if (installState == QStringLiteral("cancelling")) {
            statusText = tr("Cancelling…");
            reasonText = tr("Stopping download and cleaning up…");
        } else if (installState == QStringLiteral("failed")) {
            statusText = tr("Failed (Retry)");
            if (!installMsg.isEmpty()) {
                reasonText = tr("Last install failed: %1").arg(installMsg);
            }
        } else {
            statusText = selectable ? tr("Available") : tr("Unavailable");
        }

        QList<QTableWidgetItem *> cols = {
            roItem(item.value(QStringLiteral("name")).toString()),
            roItem(item.value(QStringLiteral("kind")).toString()),
            roItem(item.value(QStringLiteral("category")).toString()),
            roItem(fmtSize(item.value(QStringLiteral("weight_bytes")).toDouble())),
            roItem(compatBadge),
            roItem(entry.value(QStringLiteral("best_pipe_label")).toString(tr("—"))),
            roItem(ctx > 0 ? tr("%1k").arg(ctx / 1024) : tr("—")),
            roItem(statusText),
            roItem(reasonText),
        };

        for (int c = 0; c < cols.size(); ++c) {
            const bool activeDownload = (installState == QStringLiteral("installing") || installState == QStringLiteral("cancelling"));
            if (tierColor == QStringLiteral("red") || !selectable) {
                // Keep actively downloading rows selectable so the user can always click Cancel Download!
                if (!activeDownload) {
                    cols[c]->setFlags(cols[c]->flags() & ~Qt::ItemIsSelectable);
                }
                cols[c]->setForeground(QBrush(QColor(c == 4 ? QStringLiteral("#f87171") : QStringLiteral("#64748b"))));
            } else if (tierColor == QStringLiteral("green")) {
                if (c == 4) cols[c]->setForeground(QBrush(QColor(QStringLiteral("#34d399"))));
            } else if (tierColor == QStringLiteral("orange")) {
                if (c == 4) cols[c]->setForeground(QBrush(QColor(QStringLiteral("#fb923c"))));
            }
            if (c == 7) {
                if (installed || installState == QStringLiteral("installed")) {
                    cols[c]->setForeground(QBrush(QColor(QStringLiteral("#38bdf8"))));
                } else if (installState == QStringLiteral("installing") || installState == QStringLiteral("cancelling")) {
                    cols[c]->setForeground(QBrush(QColor(QStringLiteral("#fbbf24"))));
                } else if (installState == QStringLiteral("failed")) {
                    cols[c]->setForeground(QBrush(QColor(QStringLiteral("#f87171"))));
                }
            }
            if (c == 8 && installState == QStringLiteral("failed")) {
                cols[c]->setToolTip(reasonText);
            }
            catalogTable_->setItem(row, c, cols[c]);
        }
    }
    if (highlightRow >= 0 && highlightRow < catalogTable_->rowCount()) {
        catalogTable_->selectRow(highlightRow);
        if (auto *it = catalogTable_->item(highlightRow, 0)) {
            catalogTable_->scrollToItem(it, QAbstractItemView::PositionAtCenter);
        }
        pendingHighlightId_.clear();
    } else if (restoreRow >= 0 && restoreRow < catalogTable_->rowCount()) {
        catalogTable_->selectRow(restoreRow);
    }
    updateActionButtons();
}

QJsonObject CatalogPage::selectedCatalogEntry() const
{
    if (!catalogTable_ || catalogTable_->currentRow() < 0) {
        return {};
    }
    const int idx = catalogTable_->currentRow();
    return (idx >= 0 && idx < visibleItems_.size()) ? visibleItems_.at(idx).toObject() : QJsonObject{};
}

QJsonObject CatalogPage::selectedLibraryEntry() const
{
    if (!libraryTable_ || libraryTable_->currentRow() < 0) {
        return {};
    }
    const int idx = libraryTable_->currentRow();
    return (idx >= 0 && idx < libraryResults_.size()) ? libraryResults_.at(idx).toObject() : QJsonObject{};
}

void CatalogPage::updateActionButtons()
{
    const QJsonObject entry = selectedCatalogEntry();
    const QJsonObject item = entry.value(QStringLiteral("item")).toObject();
    const bool selectable = !entry.isEmpty() && entry.value(QStringLiteral("selectable")).toBool();
    const bool installed = entry.value(QStringLiteral("already_installed")).toBool();
    const QString installState = entry.value(QStringLiteral("install_state")).toString();
    const QString installJobId = entry.value(QStringLiteral("install_job_id")).toString();
    const double installPct = entry.value(QStringLiteral("install_progress")).toDouble();
    const bool autoInstallable = item.value(QStringLiteral("auto_installable")).toBool();

    if (cancelDownloadButton_) {
        const bool canCancel = (installState == QStringLiteral("installing")) && !installJobId.isEmpty();
        cancelDownloadButton_->setEnabled(canCancel);
        cancelDownloadButton_->setText(
            canCancel
                ? tr("Cancel %1 Download").arg(item.value(QStringLiteral("name")).toString())
                : tr("Cancel Download"));
    }

    if (installState == QStringLiteral("installing")) {
        installCatalogButton_->setEnabled(false);
        installCatalogButton_->setText(installPct > 0.5
            ? tr("Installing… %1%").arg(qRound(installPct))
            : tr("Installing…"));
        return;
    }
    if (installState == QStringLiteral("cancelling")) {
        installCatalogButton_->setEnabled(false);
        installCatalogButton_->setText(tr("Cancelling…"));
        return;
    }
    if (!selectable) {
        installCatalogButton_->setEnabled(false);
        installCatalogButton_->setText(tr("Install Selected Item…"));
        return;
    }
    if (installed || installState == QStringLiteral("installed")) {
        installCatalogButton_->setEnabled(false);
        installCatalogButton_->setText(tr("Already Installed"));
        return;
    }
    if (!autoInstallable) {
        installCatalogButton_->setEnabled(false);
        installCatalogButton_->setText(tr("Coming Soon — Auto-Installer Not Built Yet"));
        return;
    }
    installCatalogButton_->setEnabled(true);
    if (installState == QStringLiteral("failed")) {
        installCatalogButton_->setText(tr("Retry Install %1…").arg(item.value(QStringLiteral("name")).toString()));
    } else {
        installCatalogButton_->setText(tr("Install %1…").arg(item.value(QStringLiteral("name")).toString()));
    }
}

void CatalogPage::updateLibraryButtons()
{
    const QJsonObject r = selectedLibraryEntry();
    if (r.isEmpty()) {
        installLibraryButton_->setEnabled(false);
        installLibraryButton_->setText(tr("Download Selected Result…"));
        return;
    }
    const bool supported = r.value(QStringLiteral("supported")).toBool(true);
    const bool installed = r.value(QStringLiteral("already_installed")).toBool();
    const QString name = r.value(QStringLiteral("name")).toString();
    if (installed) {
        installLibraryButton_->setEnabled(false);
        installLibraryButton_->setText(tr("Already Installed"));
    } else if (!supported) {
        installLibraryButton_->setEnabled(false);
        installLibraryButton_->setText(tr("Won't Run on This Hardware"));
        statusLabel_->setText(tr("Blocked before download: %1 — %2").arg(name, r.value(QStringLiteral("reason")).toString()));
    } else {
        installLibraryButton_->setEnabled(true);
        installLibraryButton_->setText(tr("Download %1…").arg(name));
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
    cancelDownloadButton_->setEnabled(false);
    statusLabel_->setText(tr("Cancelling download for %1…").arg(name));
    api_->postJson(QStringLiteral("jobs/") + jobId + QStringLiteral("/cancel"), {});
}

void CatalogPage::requestCoachReview()
{
    if (!api_) {
        return;
    }
    coachReviewButton_->setEnabled(false);
    coachReviewButton_->setText(tr("Coach is reviewing…"));
    statusLabel_->setText(tr("Coach is inspecting your installed models, overlaps, and workflow fit…"));
    api_->postJson(QStringLiteral("advisor/review"), {});
}

void CatalogPage::showCoachReviewDialog(const QJsonObject &review)
{
    QDialog dlg(this);
    dlg.setWindowTitle(tr("Coach Model Store Review & Trim Advisor"));
    dlg.resize(960, 660);

    auto *layout = new QVBoxLayout(&dlg);
    layout->setSpacing(10);

    const double totalBytes = review.value(QStringLiteral("total_store_bytes")).toDouble();
    const double savingsBytes = review.value(QStringLiteral("potential_savings_bytes")).toDouble();
    const int count = review.value(QStringLiteral("installed_count")).toInt();
    const bool usedLLM = review.value(QStringLiteral("used_coach_llm")).toBool();
    const QString coachModel = review.value(QStringLiteral("coach_model_used")).toString();

    auto *header = new QLabel(
        tr("Model Store: %1 installed item(s) · %2 on disk · Potential trim savings: %3%4")
            .arg(count)
            .arg(fmtSize(totalBytes))
            .arg(fmtSize(savingsBytes))
            .arg(usedLLM && !coachModel.isEmpty() ? tr(" · Reviewed by Coach (%1)").arg(coachModel) : QString()),
        &dlg);
    header->setObjectName(QStringLiteral("heroTitle"));
    header->setWordWrap(true);
    layout->addWidget(header);

    auto *summaryBox = new QGroupBox(tr("Coach Summary"), &dlg);
    auto *summaryLay = new QVBoxLayout(summaryBox);
    auto *summaryLbl = new QLabel(review.value(QStringLiteral("coach_summary")).toString(), summaryBox);
    summaryLbl->setWordWrap(true);
    summaryLay->addWidget(summaryLbl);
    layout->addWidget(summaryBox);

    // Overlaps & Trim Opportunities
    const QJsonArray overlaps = review.value(QStringLiteral("overlaps")).toArray();
    auto *ovBox = new QGroupBox(
        overlaps.isEmpty()
            ? tr("Overlap & Trim Check — No Overlaps Found")
            : tr("Detected Overlaps & Trim Opportunities (%1)").arg(overlaps.size()),
        &dlg);
    auto *ovLay = new QVBoxLayout(ovBox);
    auto *ovText = new QPlainTextEdit(ovBox);
    ovText->setReadOnly(true);
    ovText->setMaximumHeight(130);
    if (overlaps.isEmpty()) {
        ovText->setPlainText(tr("Every installed model covers a distinct role on your hardware. No trimming needed!"));
    } else {
        QStringList lines;
        for (const QJsonValue &v : overlaps) {
            const QJsonObject o = v.toObject();
            lines << QStringLiteral("• %1 (reclaim %2)\n  Keep: %3  |  Trim candidates: %4\n  %5")
                         .arg(o.value(QStringLiteral("group_label")).toString(),
                              fmtSize(o.value(QStringLiteral("reclaimable_bytes")).toDouble()),
                              o.value(QStringLiteral("keep_suggestion")).toString(),
                              [&]() {
                                  QStringList ts;
                                  for (const QJsonValue &tv : o.value(QStringLiteral("trim_suggestions")).toArray()) {
                                      ts << tv.toString();
                                  }
                                  return ts.join(QStringLiteral(", "));
                              }(),
                              o.value(QStringLiteral("explanation")).toString());
        }
        ovText->setPlainText(lines.join(QStringLiteral("\n\n")));
    }
    ovLay->addWidget(ovText);
    layout->addWidget(ovBox);

    // Per-Model Workflow Breakdown Table
    const QJsonArray items = review.value(QStringLiteral("items")).toArray();
    auto *itemsBox = new QGroupBox(tr("Installed Model & Tool Breakdown"), &dlg);
    auto *itemsLay = new QVBoxLayout(itemsBox);
    auto *table = new QTableWidget(itemsBox);
    initCatalogTable(table, {
        tr("Model / Tool"), tr("Role & Workflows"), tr("Size"), tr("Runs On"), tr("Verdict"), tr("How It Helps & Why")
    });
    table->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    table->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    table->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    table->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    table->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    table->horizontalHeader()->setSectionResizeMode(5, QHeaderView::Stretch);
    table->setRowCount(items.size());

    for (int row = 0; row < items.size(); ++row) {
        const QJsonObject it = items.at(row).toObject();
        QStringList pipes;
        for (const QJsonValue &pv : it.value(QStringLiteral("compatible_pipes")).toArray()) {
            pipes << pv.toString();
        }
        const QString verdict = it.value(QStringLiteral("verdict")).toString();
        QString verdictLbl = tr("Keep");
        QColor vColor(QStringLiteral("#34d399"));
        if (verdict == QStringLiteral("trim_candidate")) {
            verdictLbl = tr("Trim Candidate");
            vColor = QColor(QStringLiteral("#fb923c"));
        } else if (verdict == QStringLiteral("incompatible")) {
            verdictLbl = tr("Incompatible");
            vColor = QColor(QStringLiteral("#f87171"));
        }

        const QString helpAndWhy = it.value(QStringLiteral("how_it_helps")).toString()
            + QStringLiteral("  —  ") + it.value(QStringLiteral("verdict_reason")).toString();

        auto *nameCell = roItem(it.value(QStringLiteral("name")).toString());
        const bool canUninstall = it.value(QStringLiteral("can_uninstall")).toBool();
        nameCell->setData(Qt::UserRole, it.value(QStringLiteral("provider")).toString());
        nameCell->setData(Qt::UserRole + 1, it.value(QStringLiteral("install_ref")).toString());
        nameCell->setData(Qt::UserRole + 2, canUninstall);
        nameCell->setData(Qt::UserRole + 3, verdict);
        nameCell->setData(Qt::UserRole + 4, it.value(QStringLiteral("size_bytes")).toDouble());
        if (canUninstall) {
            nameCell->setFlags(nameCell->flags() | Qt::ItemIsUserCheckable);
            nameCell->setCheckState(Qt::Unchecked);
        }

        auto *verdictCell = roItem(verdictLbl);
        verdictCell->setForeground(QBrush(vColor));

        table->setItem(row, 0, nameCell);
        table->setItem(row, 1, roItem(it.value(QStringLiteral("role_label")).toString()));
        table->setItem(row, 2, roItem(fmtSize(it.value(QStringLiteral("size_bytes")).toDouble())));
        table->setItem(row, 3, roItem(pipes.isEmpty() ? tr("None") : pipes.join(QStringLiteral(", "))));
        table->setItem(row, 4, verdictCell);
        table->setItem(row, 5, roItem(helpAndWhy));
    }
    table->setSelectionMode(QAbstractItemView::ExtendedSelection);
    itemsLay->addWidget(table, 1);

    auto *btnRow = new QHBoxLayout;
    auto *checkTrimBtn = new QPushButton(tr("Check Trim Candidates"), itemsBox);
    auto *clearCheckBtn = new QPushButton(tr("Clear Checks"), itemsBox);
    clearCheckBtn->setEnabled(false);
    auto *trimBtn = new QPushButton(tr("Remove Selected…"), itemsBox);
    trimBtn->setObjectName(QStringLiteral("dangerBtn"));
    trimBtn->setEnabled(false);
    auto *closeBtn = new QPushButton(tr("Close"), &dlg);
    btnRow->addWidget(checkTrimBtn);
    btnRow->addWidget(clearCheckBtn);
    btnRow->addStretch(1);
    btnRow->addWidget(trimBtn);
    btnRow->addWidget(closeBtn);
    itemsLay->addLayout(btnRow);
    layout->addWidget(itemsBox, 1);

    auto collectCheckedOrSelected = [table]() -> QList<int> {
        QList<int> checked;
        for (int r = 0; r < table->rowCount(); ++r) {
            auto *it = table->item(r, 0);
            if (it && it->data(Qt::UserRole + 2).toBool() && it->checkState() == Qt::Checked) {
                checked.append(r);
            }
        }
        if (!checked.isEmpty()) {
            return checked;
        }
        QList<int> selected;
        for (const QModelIndex &idx : table->selectionModel()->selectedRows()) {
            auto *it = table->item(idx.row(), 0);
            if (it && it->data(Qt::UserRole + 2).toBool()) {
                selected.append(idx.row());
            }
        }
        return selected;
    };

    auto refreshTrimButton = [table, trimBtn, clearCheckBtn, collectCheckedOrSelected]() {
        int checkedCount = 0;
        for (int r = 0; r < table->rowCount(); ++r) {
            auto *it = table->item(r, 0);
            if (it && it->checkState() == Qt::Checked) {
                ++checkedCount;
            }
        }
        clearCheckBtn->setEnabled(checkedCount > 0);
        const QList<int> targets = collectCheckedOrSelected();
        if (targets.isEmpty()) {
            trimBtn->setEnabled(false);
            const int cur = table->currentRow();
            const bool protectedRow = cur >= 0 && table->item(cur, 0)
                && !table->item(cur, 0)->data(Qt::UserRole + 2).toBool();
            trimBtn->setText(protectedRow
                ? tr("Protected (Active Assignment / Tool)")
                : tr("Remove Selected…"));
            return;
        }
        double bytes = 0.0;
        for (int r : targets) {
            bytes += table->item(r, 0)->data(Qt::UserRole + 4).toDouble();
        }
        trimBtn->setEnabled(true);
        if (targets.size() == 1) {
            trimBtn->setText(tr("Remove %1 (%2)…").arg(table->item(targets.first(), 0)->text(), fmtSize(bytes)));
        } else {
            trimBtn->setText(tr("Remove %1 Models (%2)…").arg(targets.size()).arg(fmtSize(bytes)));
        }
    };

    connect(table, &QTableWidget::itemSelectionChanged, &dlg, refreshTrimButton);
    connect(table, &QTableWidget::itemChanged, &dlg, [refreshTrimButton](QTableWidgetItem *it) {
        if (it && it->column() == 0) {
            refreshTrimButton();
        }
    });
    connect(checkTrimBtn, &QPushButton::clicked, &dlg, [table, refreshTrimButton]() {
        for (int r = 0; r < table->rowCount(); ++r) {
            auto *it = table->item(r, 0);
            if (!it || !it->data(Qt::UserRole + 2).toBool()) {
                continue;
            }
            const QString v = it->data(Qt::UserRole + 3).toString();
            if (v == QStringLiteral("trim_candidate") || v == QStringLiteral("incompatible")) {
                it->setCheckState(Qt::Checked);
            }
        }
        refreshTrimButton();
    });
    connect(clearCheckBtn, &QPushButton::clicked, &dlg, [table, refreshTrimButton]() {
        for (int r = 0; r < table->rowCount(); ++r) {
            if (auto *it = table->item(r, 0); it && (it->flags() & Qt::ItemIsUserCheckable)) {
                it->setCheckState(Qt::Unchecked);
            }
        }
        refreshTrimButton();
    });

    connect(trimBtn, &QPushButton::clicked, &dlg, [this, table, &dlg, collectCheckedOrSelected]() {
        if (!api_) {
            return;
        }
        const QList<int> rows = collectCheckedOrSelected();
        if (rows.isEmpty()) {
            return;
        }
        QList<PendingReviewUninstall> batch;
        QStringList names;
        double bytes = 0.0;
        for (int r : rows) {
            auto *it = table->item(r, 0);
            if (!it || !it->data(Qt::UserRole + 2).toBool()) {
                continue;
            }
            PendingReviewUninstall item;
            item.name = it->text();
            item.provider = it->data(Qt::UserRole).toString();
            item.installRef = it->data(Qt::UserRole + 1).toString();
            bytes += it->data(Qt::UserRole + 4).toDouble();
            names << QStringLiteral("• %1 (%2)").arg(item.name, item.installRef);
            batch.append(item);
        }
        if (batch.isEmpty()) {
            return;
        }
        const auto ans = QMessageBox::question(
            &dlg,
            tr("Confirm Trim / Remove"),
            tr("Delete %1 model(s) (%2) from your Romy-managed model store?\n\n%3")
                .arg(batch.size())
                .arg(fmtSize(bytes), names.join(QLatin1Char('\n'))),
            QMessageBox::Yes | QMessageBox::Cancel,
            QMessageBox::Cancel);
        if (ans != QMessageBox::Yes) {
            return;
        }
        reopenReviewAfterUninstall_ = true;
        reviewUninstallQueue_ = batch;
        reviewUninstallErrors_.clear();
        reviewUninstallDone_ = 0;
        reviewUninstallTotal_ = batch.size();
        dlg.accept();
        dispatchNextReviewUninstall();
    });
    connect(closeBtn, &QPushButton::clicked, &dlg, &QDialog::accept);

    dlg.exec();
}

void CatalogPage::dispatchNextReviewUninstall()
{
    if (!api_) {
        return;
    }
    if (reviewUninstallQueue_.isEmpty()) {
        const int total = reviewUninstallTotal_;
        const QStringList errs = reviewUninstallErrors_;
        reviewUninstallTotal_ = 0;
        reviewUninstallDone_ = 0;
        reviewUninstallErrors_.clear();
        statusLabel_->setText(
            errs.isEmpty()
                ? tr("Removed %1 model(s) from store.").arg(total)
                : tr("Finished trimming %1 model(s) with %2 error(s).").arg(total).arg(errs.size()));
        if (!errs.isEmpty()) {
            QMessageBox::warning(this, tr("Trim Completed with Errors"), errs.join(QLatin1Char('\n')));
        }
        refresh();
        if (reopenReviewAfterUninstall_) {
            reopenReviewAfterUninstall_ = false;
            requestCoachReview();
        }
        return;
    }

    const PendingReviewUninstall next = reviewUninstallQueue_.takeFirst();
    statusLabel_->setText(
        tr("Removing %1 of %2: %3…")
            .arg(reviewUninstallDone_ + 1)
            .arg(reviewUninstallTotal_)
            .arg(next.name));
    QJsonObject payload{
        {QStringLiteral("provider"), next.provider},
        {QStringLiteral("install_ref"), next.installRef},
        {QStringLiteral("approved"), true},
    };
    api_->postJson(QStringLiteral("advisor/catalog/uninstall"), payload);
}

void CatalogPage::installSelectedItem()
{
    if (!api_) {
        return;
    }
    const QJsonObject entry = selectedCatalogEntry();
    if (entry.isEmpty() || !entry.value(QStringLiteral("selectable")).toBool()) {
        return;
    }
    const QJsonObject item = entry.value(QStringLiteral("item")).toObject();
    if (!item.value(QStringLiteral("auto_installable")).toBool()) {
        return;
    }
    const QString itemId = item.value(QStringLiteral("id")).toString();
    const QString name = item.value(QStringLiteral("name")).toString();
    const QString backendId = targetPipeCombo_->currentData().toString();

    const auto ans = QMessageBox::question(
        this,
        tr("Install %1").arg(name),
        tr("Install %1 into Romy's managed storage?\n\n%2\n\nRomy will handle downloading, wiring, and verification automatically.")
            .arg(name, entry.value(QStringLiteral("reason")).toString()),
        QMessageBox::Yes | QMessageBox::Cancel,
        QMessageBox::Cancel);
    if (ans != QMessageBox::Yes) {
        return;
    }

    QJsonObject payload{
        {QStringLiteral("item_id"), itemId},
        {QStringLiteral("approved"), true},
    };
    if (!backendId.isEmpty() && item.value(QStringLiteral("provider")).toString() == QStringLiteral("ollama")) {
        payload.insert(QStringLiteral("backend_id"), backendId);
    }
    pendingHighlightId_ = itemId.toLower();
    statusLabel_->setText(tr("Starting managed installation of %1…").arg(name));
    api_->postJson(QStringLiteral("advisor/catalog/install"), payload);
}

void CatalogPage::searchOllamaLibrary()
{
    if (!api_) {
        return;
    }
    const QString query = librarySearchEdit_->text().trimmed();
    if (splitter_) {
        const QList<int> sizes = splitter_->sizes();
        if (sizes.size() == 2 && sizes[1] < 200) {
            const int total = sizes[0] + sizes[1];
            splitter_->setSizes({total * 2 / 5, total * 3 / 5});
        }
    }
    if (query.isEmpty()) {
        statusLabel_->setText(tr("Loading popular models from the Ollama Library…"));
        api_->getJson(QStringLiteral("catalog/ollama/search"));
        return;
    }
    QUrlQuery q;
    q.addQueryItem(QStringLiteral("q"), query);
    statusLabel_->setText(tr("Searching Ollama Library for '%1'…").arg(query));
    api_->getJson(QStringLiteral("catalog/ollama/search"), q);
}

void CatalogPage::installLibrarySelection()
{
    if (!api_) {
        return;
    }
    const QJsonObject r = selectedLibraryEntry();
    if (r.isEmpty()) {
        return;
    }
    if (!r.value(QStringLiteral("supported")).toBool(true)) {
        QMessageBox::warning(
            this,
            tr("Incompatible Model Blocked"),
            tr("'%1' cannot run on this machine's hardware:\n\n%2")
                .arg(r.value(QStringLiteral("name")).toString(),
                     r.value(QStringLiteral("reason")).toString()));
        return;
    }
    const QString model = r.value(QStringLiteral("name")).toString().trimmed();
    const QString backendId = targetPipeCombo_->currentData().toString();
    if (model.isEmpty()) {
        return;
    }
    const QString pipeDesc = targetPipeCombo_->currentText().isEmpty()
        ? tr("Romy's best available compute pipe")
        : targetPipeCombo_->currentText();
    const auto ans = QMessageBox::question(
        this,
        tr("Confirm Library Download"),
        tr("Download '%1' (~%2) into your Romy-managed model store via %3?\n\nHardware fit: %4")
            .arg(model,
                 fmtSize(r.value(QStringLiteral("estimated_bytes")).toDouble()),
                 pipeDesc,
                 r.value(QStringLiteral("reason")).toString()),
        QMessageBox::Yes | QMessageBox::Cancel,
        QMessageBox::Cancel);
    if (ans == QMessageBox::Yes) {
        pendingHighlightId_ = QStringLiteral("model:") + model.toLower();
        QJsonObject payload{
            {QStringLiteral("item_id"), QStringLiteral("model:") + model},
            {QStringLiteral("summary_hint"), r.value(QStringLiteral("summary")).toString()},
            {QStringLiteral("estimated_bytes"), r.value(QStringLiteral("estimated_bytes")).toDouble()},
            {QStringLiteral("approved"), true},
        };
        if (!backendId.isEmpty()) {
            payload.insert(QStringLiteral("backend_id"), backendId);
        }
        statusLabel_->setText(tr("Starting download of '%1' from Ollama Library…").arg(model));
        api_->postJson(QStringLiteral("advisor/catalog/install"), payload);
    }
}
