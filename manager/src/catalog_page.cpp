#include "catalog_page.h"

#include <QAbstractItemView>
#include <QBrush>
#include <QColor>
#include <QComboBox>
#include <QGroupBox>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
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
    layout->setSpacing(12);

    hardwareBanner_ = new QLabel(
        tr("Software Center: Green runs on all of your machine's compute pipes · "
           "Orange runs on specific pipe(s) only · Red won't run on your hardware and is pushed to the bottom."),
        this);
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

    // Hardware-Gated Curated Sources Catalog
    auto *catGroup = new QGroupBox(tr("Hardware-Gated Sources Catalog (Models, Apps && Tools)"), this);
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
    catActions->addWidget(installCatalogButton_);
    catActions->addStretch(1);

    catLayout->addWidget(catalogTable_, 1);
    catLayout->addLayout(catActions);
    layout->addWidget(catGroup, 2);

    // Live Ollama Library Search
    auto *libGroup = new QGroupBox(tr("Search Ollama Library (Additional Models)"), this);
    auto *libLayout = new QVBoxLayout(libGroup);
    auto *searchRow = new QHBoxLayout;
    librarySearchEdit_ = new QLineEdit(libGroup);
    librarySearchEdit_->setClearButtonEnabled(true);
    librarySearchEdit_->setPlaceholderText(tr("Search Ollama Library (e.g. qwen2.5, mistral, llama3.2, gemma2)…"));
    auto *searchBtn = new QPushButton(tr("Search"), libGroup);
    installLibraryButton_ = new QPushButton(tr("Download Selected Result…"), libGroup);
    installLibraryButton_->setEnabled(false);
    searchRow->addWidget(librarySearchEdit_, 1);
    searchRow->addWidget(searchBtn);
    searchRow->addWidget(installLibraryButton_);
    libLayout->addLayout(searchRow);

    libraryTable_ = new QTableWidget(libGroup);
    initCatalogTable(libraryTable_, {tr("Model"), tr("Summary"), tr("Source")});
    libraryTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    libraryTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::Stretch);
    libraryTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    libraryTable_->setMaximumHeight(150);
    libLayout->addWidget(libraryTable_);
    layout->addWidget(libGroup, 1);

    statusLabel_ = new QLabel(tr("Ready"), this);
    statusLabel_->setWordWrap(true);
    layout->addWidget(statusLabel_);

    connect(refreshBtn, &QPushButton::clicked, this, &CatalogPage::refresh);
    connect(categoryCombo_, qOverload<int>(&QComboBox::currentIndexChanged),
            this, [this](int) { populateCatalog(); });
    connect(filterEdit_, &QLineEdit::textChanged, this, [this](const QString &) { populateCatalog(); });
    connect(catalogTable_, &QTableWidget::itemSelectionChanged, this, &CatalogPage::updateActionButtons);
    connect(installCatalogButton_, &QPushButton::clicked, this, &CatalogPage::installSelectedItem);
    connect(searchBtn, &QPushButton::clicked, this, &CatalogPage::searchOllamaLibrary);
    connect(librarySearchEdit_, &QLineEdit::returnPressed, this, &CatalogPage::searchOllamaLibrary);
    connect(libraryTable_, &QTableWidget::itemSelectionChanged, this, [this]() {
        installLibraryButton_->setEnabled(libraryTable_->currentRow() >= 0);
    });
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
            if (v.toObject().value(QStringLiteral("install_state")).toString() == QStringLiteral("installing")) {
                anyInstalling = true;
                break;
            }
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
        for (int row = 0; row < libraryResults_.size(); ++row) {
            const QJsonObject r = libraryResults_.at(row).toObject();
            libraryTable_->setItem(row, 0, roItem(r.value(QStringLiteral("name")).toString()));
            libraryTable_->setItem(row, 1, roItem(r.value(QStringLiteral("summary")).toString()));
            libraryTable_->setItem(row, 2, roItem(r.value(QStringLiteral("source")).toString()));
        }
        statusLabel_->setText(tr("Found %1 Ollama Library result(s).").arg(libraryResults_.size()));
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
    if (endpoint == QStringLiteral("advisor/catalog")
        || endpoint == QStringLiteral("advisor/catalog/install")
        || endpoint == QStringLiteral("catalog/ollama/search")
        || endpoint.endsWith(QStringLiteral("/models/install"))) {
        statusLabel_->setText(tr("Error (%1): %2").arg(endpoint, message));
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
            if (tierColor == QStringLiteral("red") || !selectable) {
                cols[c]->setFlags(cols[c]->flags() & ~Qt::ItemIsSelectable);
                cols[c]->setForeground(QBrush(QColor(c == 4 ? QStringLiteral("#f87171") : QStringLiteral("#64748b"))));
            } else if (tierColor == QStringLiteral("green")) {
                if (c == 4) cols[c]->setForeground(QBrush(QColor(QStringLiteral("#34d399"))));
            } else if (tierColor == QStringLiteral("orange")) {
                if (c == 4) cols[c]->setForeground(QBrush(QColor(QStringLiteral("#fb923c"))));
            }
            if (c == 7) {
                if (installed || installState == QStringLiteral("installed")) {
                    cols[c]->setForeground(QBrush(QColor(QStringLiteral("#38bdf8"))));
                } else if (installState == QStringLiteral("installing")) {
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

void CatalogPage::updateActionButtons()
{
    const QJsonObject entry = selectedCatalogEntry();
    const QJsonObject item = entry.value(QStringLiteral("item")).toObject();
    const bool selectable = !entry.isEmpty() && entry.value(QStringLiteral("selectable")).toBool();
    const bool installed = entry.value(QStringLiteral("already_installed")).toBool();
    const QString installState = entry.value(QStringLiteral("install_state")).toString();
    const double installPct = entry.value(QStringLiteral("install_progress")).toDouble();
    const bool autoInstallable = item.value(QStringLiteral("auto_installable")).toBool();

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
    if (installState == QStringLiteral("installing")) {
        installCatalogButton_->setEnabled(false);
        installCatalogButton_->setText(installPct > 0.5
            ? tr("Installing… %1%").arg(qRound(installPct))
            : tr("Installing…"));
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
    if (query.isEmpty()) {
        return;
    }
    QUrlQuery q;
    q.addQueryItem(QStringLiteral("q"), query);
    statusLabel_->setText(tr("Searching Ollama Library for '%1'…").arg(query));
    api_->getJson(QStringLiteral("catalog/ollama/search"), q);
}

void CatalogPage::installLibrarySelection()
{
    if (!api_ || libraryTable_->currentRow() < 0) {
        return;
    }
    const QString model = libraryTable_->item(libraryTable_->currentRow(), 0)->text().trimmed();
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
        tr("Download '%1' into your Romy-managed model store via %2?").arg(model, pipeDesc),
        QMessageBox::Yes | QMessageBox::Cancel,
        QMessageBox::Cancel);
    if (ans == QMessageBox::Yes) {
        pendingHighlightId_ = QStringLiteral("model:") + model.toLower();
        QJsonObject payload{
            {QStringLiteral("item_id"), QStringLiteral("model:") + model},
            {QStringLiteral("approved"), true},
        };
        if (!backendId.isEmpty()) {
            payload.insert(QStringLiteral("backend_id"), backendId);
        }
        statusLabel_->setText(tr("Starting download of '%1' from Ollama Library…").arg(model));
        api_->postJson(QStringLiteral("advisor/catalog/install"), payload);
    }
}
