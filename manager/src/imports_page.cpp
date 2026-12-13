#include "imports_page.h"

#include <QAbstractItemView>
#include <QComboBox>
#include <QFileDialog>
#include <QFormLayout>
#include <QGroupBox>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonArray>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QSplitter>
#include <QTabWidget>
#include <QTableWidget>
#include <QTimer>
#include <QUrl>
#include <QVBoxLayout>

namespace {

QTableWidgetItem *makeItem(const QString &text)
{
    auto *item = new QTableWidgetItem(text);
    item->setFlags(item->flags() & ~Qt::ItemIsEditable);
    return item;
}

void setupTable(QTableWidget *table, const QStringList &headers)
{
    table->setColumnCount(headers.size());
    table->setHorizontalHeaderLabels(headers);
    table->setSelectionBehavior(QAbstractItemView::SelectRows);
    table->setSelectionMode(QAbstractItemView::SingleSelection);
    table->setAlternatingRowColors(true);
    table->verticalHeader()->setVisible(false);
    table->setEditTriggers(QAbstractItemView::NoEditTriggers);
}

QString formatByteSize(qint64 bytes)
{
    if (bytes < 1024) {
        return QStringLiteral("%1 B").arg(bytes);
    }
    const double kib = static_cast<double>(bytes) / 1024.0;
    if (kib < 1024.0) {
        return QStringLiteral("%1 KiB").arg(kib, 0, 'f', 1);
    }
    const double mib = kib / 1024.0;
    if (mib < 1024.0) {
        return QStringLiteral("%1 MiB").arg(mib, 0, 'f', 1);
    }
    return QStringLiteral("%1 GiB").arg(mib / 1024.0, 0, 'f', 2);
}

} // namespace

ImportsPage::ImportsPage(CoreApiClient *api, QWidget *parent)
    : QWidget(parent)
    , api_(api)
{
    auto *layout = new QVBoxLayout(this);

    auto *intro = new QLabel(
        tr("Import local models into Romy-managed storage (copied & SHA-256 verified first; originals stay untouched until you explicitly remove them)."),
        this);
    intro->setObjectName(QStringLiteral("pageSubtitle"));
    intro->setWordWrap(true);
    layout->addWidget(intro);

    statusLabel_ = new QLabel(tr("Ready"), this);
    statusLabel_->setObjectName(QStringLiteral("pageSubtitle"));
    statusLabel_->setWordWrap(true);
    layout->addWidget(statusLabel_);

    auto *tabs = new QTabWidget(this);

    // Tab 1: Local Model Import (Explicit 3-way choice)
    auto *importTab = new QWidget(tabs);
    auto *importLayout = new QVBoxLayout(importTab);
    importLayout->setContentsMargins(6, 6, 6, 6);

    auto *importSplitter = new QSplitter(Qt::Vertical, importTab);
    importSplitter->setChildrenCollapsible(true);
    importSplitter->setHandleWidth(6);

    auto *selectGroup = new QGroupBox(tr("Import Local Model Into Romy Managed Storage"), importSplitter);
    auto *form = new QFormLayout(selectGroup);

    providerCombo_ = new QComboBox(selectGroup);
    providerCombo_->addItem(tr("llama.cpp (GGUF model)"), QStringLiteral("llama.cpp"));
    providerCombo_->addItem(tr("ComfyUI (Safetensors / Checkpoint)"), QStringLiteral("comfyui"));
    form->addRow(tr("Target provider"), providerCombo_);

    auto *sourceRow = new QWidget(selectGroup);
    auto *sourceRowLayout = new QHBoxLayout(sourceRow);
    sourceRowLayout->setContentsMargins(0, 0, 0, 0);
    sourcePathEdit_ = new QLineEdit(sourceRow);
    sourcePathEdit_->setClearButtonEnabled(true);
    sourcePathEdit_->setPlaceholderText(tr("Select an existing local .gguf or .safetensors file…"));
    auto *browseButton = new QPushButton(tr("Browse…"), sourceRow);
    sourceRowLayout->addWidget(sourcePathEdit_, 1);
    sourceRowLayout->addWidget(browseButton);
    form->addRow(tr("Local source file"), sourceRow);

    subdirEdit_ = new QLineEdit(selectGroup);
    subdirEdit_->setClearButtonEnabled(true);
    subdirEdit_->setPlaceholderText(tr("Optional relative subfolder (e.g. checkpoints, loras)"));
    form->addRow(tr("Target subfolder"), subdirEdit_);

    auto *offerButtons = new QHBoxLayout;
    previewButton_ = new QPushButton(tr("Preview Import (Read-Only)"), selectGroup);
    declineButton_ = new QPushButton(tr("Decline"), selectGroup);
    importButton_ = new QPushButton(tr("Import && Keep Original…"), selectGroup);
    declineButton_->setEnabled(false);
    importButton_->setEnabled(false);
    offerButtons->addWidget(previewButton_);
    offerButtons->addWidget(declineButton_);
    offerButtons->addWidget(importButton_);
    offerButtons->addStretch(1);
    form->addRow(QString(), offerButtons);

    previewSummary_ = new QPlainTextEdit(selectGroup);
    previewSummary_->setReadOnly(true);
    previewSummary_->setPlaceholderText(
        tr("Choose a local model file and click Preview Import to inspect format metadata and "
           "target destination inside Romy's managed storage before making any change."));
    form->addRow(tr("Import preview"), previewSummary_);

    auto *historyGroup = new QGroupBox(tr("Manage Import History && Separate Original Removal"), importSplitter);
    auto *historyLayout = new QVBoxLayout(historyGroup);

    importsTable_ = new QTableWidget(historyGroup);
    setupTable(importsTable_, {
        tr("ID"), tr("Provider"), tr("Format"), tr("Status"),
        tr("Romy-Owned Copy"), tr("Original Source"), tr("Message")
    });
    importsTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    importsTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    importsTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    importsTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    importsTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::Stretch);
    importsTable_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::Stretch);
    importsTable_->horizontalHeader()->setSectionResizeMode(6, QHeaderView::Stretch);

    auto *historyActions = new QHBoxLayout;
    refreshImportsButton_ = new QPushButton(tr("Refresh"), historyGroup);
    removeSourceButton_ = new QPushButton(tr("Remove Original (After Verified Copy)…"), historyGroup);
    removeSourceButton_->setEnabled(false);
    historyActions->addWidget(refreshImportsButton_);
    historyActions->addStretch(1);
    historyActions->addWidget(removeSourceButton_);

    historyLayout->addWidget(importsTable_, 1);
    historyLayout->addLayout(historyActions);

    importSplitter->addWidget(selectGroup);
    importSplitter->addWidget(historyGroup);
    importSplitter->setStretchFactor(0, 1);
    importSplitter->setStretchFactor(1, 2);
    importSplitter->setSizes({290, 360});
    importLayout->addWidget(importSplitter, 1);

    tabs->addTab(importTab, tr("Model Import"));

    // Tab 2: Verifiable Ownership Ledger & Managed Runtimes
    auto *ownershipTab = new QWidget(tabs);
    auto *ownershipLayout = new QVBoxLayout(ownershipTab);
    ownershipLayout->setContentsMargins(6, 6, 6, 6);

    auto *ownershipSplitter = new QSplitter(Qt::Vertical, ownershipTab);
    ownershipSplitter->setChildrenCollapsible(true);
    ownershipSplitter->setHandleWidth(6);

    auto *runtimesGroup = new QGroupBox(tr("Runtime Ownership Verification"), ownershipSplitter);
    auto *runtimesLayout = new QVBoxLayout(runtimesGroup);
    runtimesTable_ = new QTableWidget(runtimesGroup);
    setupTable(runtimesTable_, {
        tr("Backend"), tr("Provider"), tr("Management"),
        tr("Ownership Proof"), tr("Managed Store"), tr("Detail")
    });
    runtimesTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    runtimesTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    runtimesTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    runtimesTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    runtimesTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    runtimesTable_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::Stretch);

    auto *rtActions = new QHBoxLayout;
    attestRuntimeButton_ = new QPushButton(tr("Verify && Attest Selected Managed Runtime"), runtimesGroup);
    attestRuntimeButton_->setEnabled(false);
    rtActions->addWidget(attestRuntimeButton_);
    rtActions->addStretch(1);

    runtimesLayout->addWidget(runtimesTable_, 1);
    runtimesLayout->addLayout(rtActions);

    auto *recordsGroup = new QGroupBox(tr("Ownership Ledger (Verified Romy-Owned Resources)"), ownershipSplitter);
    auto *recordsLayout = new QVBoxLayout(recordsGroup);
    recordsTable_ = new QTableWidget(recordsGroup);
    setupTable(recordsTable_, {
        tr("Record"), tr("Kind"), tr("Provider"), tr("Origin"),
        tr("Original Disposition"), tr("Target Path"), tr("Verified At")
    });
    recordsTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    recordsTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    recordsTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    recordsTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    recordsTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    recordsTable_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::Stretch);
    recordsTable_->horizontalHeader()->setSectionResizeMode(6, QHeaderView::ResizeToContents);

    auto *recActions = new QHBoxLayout;
    verifyOwnershipButton_ = new QPushButton(tr("Verify All Ownership Now"), recordsGroup);
    auto *refreshOwnershipButton = new QPushButton(tr("Refresh"), recordsGroup);
    recActions->addWidget(verifyOwnershipButton_);
    recActions->addStretch(1);
    recActions->addWidget(refreshOwnershipButton);

    recordsLayout->addWidget(recordsTable_, 1);
    recordsLayout->addLayout(recActions);

    ownershipSplitter->addWidget(runtimesGroup);
    ownershipSplitter->addWidget(recordsGroup);
    ownershipSplitter->setStretchFactor(0, 1);
    ownershipSplitter->setStretchFactor(1, 1);
    ownershipSplitter->setSizes({320, 320});
    ownershipLayout->addWidget(ownershipSplitter, 1);

    tabs->addTab(ownershipTab, tr("Ownership Ledger"));
    layout->addWidget(tabs, 1);

    pollTimer_ = new QTimer(this);
    pollTimer_->setInterval(2000);
    connect(pollTimer_, &QTimer::timeout, this, &ImportsPage::refresh);

    connect(browseButton, &QPushButton::clicked, this, &ImportsPage::browseSourceFile);
    connect(previewButton_, &QPushButton::clicked, this, &ImportsPage::previewImport);
    connect(declineButton_, &QPushButton::clicked, this, &ImportsPage::declinePreview);
    connect(importButton_, &QPushButton::clicked, this, &ImportsPage::startImportRetain);
    connect(refreshImportsButton_, &QPushButton::clicked, this, &ImportsPage::refresh);
    connect(removeSourceButton_, &QPushButton::clicked, this, &ImportsPage::removeSelectedSource);
    connect(attestRuntimeButton_, &QPushButton::clicked, this, &ImportsPage::attestSelectedRuntime);
    connect(verifyOwnershipButton_, &QPushButton::clicked, this, &ImportsPage::verifyAllOwnership);
    connect(refreshOwnershipButton, &QPushButton::clicked, this, &ImportsPage::refresh);

    connect(importsTable_, &QTableWidget::itemSelectionChanged,
            this, &ImportsPage::updateImportButtons);
    connect(runtimesTable_, &QTableWidget::itemSelectionChanged,
            this, &ImportsPage::updateRuntimeButtons);

    if (api_) {
        connect(api_, &CoreApiClient::requestSucceeded, this, &ImportsPage::handleResponse);
        connect(api_, &CoreApiClient::requestFailed, this, &ImportsPage::handleFailure);
    }
}

void ImportsPage::refresh()
{
    if (!api_) {
        return;
    }
    api_->getJson(QStringLiteral("manage/imports"));
}

void ImportsPage::browseSourceFile()
{
    const QString filter = tr("Model files (*.gguf *.safetensors *.ckpt *.pt *.pth *.bin *.onnx);;All files (*)");
    const QString path = QFileDialog::getOpenFileName(
        this, tr("Select local model file to preview for import"), sourcePathEdit_->text(), filter);
    if (!path.isEmpty()) {
        sourcePathEdit_->setText(path);
        if (path.endsWith(QStringLiteral(".gguf"), Qt::CaseInsensitive)) {
            providerCombo_->setCurrentIndex(0);
        } else if (path.endsWith(QStringLiteral(".safetensors"), Qt::CaseInsensitive)
                   || path.endsWith(QStringLiteral(".ckpt"), Qt::CaseInsensitive)) {
            providerCombo_->setCurrentIndex(1);
        }
        previewImport();
    }
}

void ImportsPage::previewImport()
{
    if (!api_) {
        return;
    }
    const QString source = sourcePathEdit_->text().trimmed();
    if (source.isEmpty()) {
        QMessageBox::information(this, tr("Preview Import"), tr("Select a local model file first."));
        return;
    }
    currentPreview_ = {};
    declineButton_->setEnabled(false);
    importButton_->setEnabled(false);
    previewSummary_->setPlainText(tr("Inspecting %1 (read-only)…").arg(source));

    QJsonObject body;
    body.insert(QStringLiteral("provider"), providerCombo_->currentData().toString());
    body.insert(QStringLiteral("source_path"), source);
    if (!subdirEdit_->text().trimmed().isEmpty()) {
        body.insert(QStringLiteral("target_subdir"), subdirEdit_->text().trimmed());
    }
    api_->postJson(QStringLiteral("manage/imports/preview"), body);
}

void ImportsPage::declinePreview()
{
    if (!api_ || currentPreview_.isEmpty()) {
        return;
    }
    QJsonObject body;
    body.insert(QStringLiteral("candidate_id"), currentPreview_.value(QStringLiteral("candidate_id")).toString());
    body.insert(QStringLiteral("kind"), QStringLiteral("local-model-file"));
    body.insert(QStringLiteral("label"), currentPreview_.value(QStringLiteral("source_path")).toString());
    body.insert(QStringLiteral("reason"), QStringLiteral("User declined import in Romy Manager"));
    api_->postJson(QStringLiteral("manage/imports/decline"), body);
    currentPreview_ = {};
    declineButton_->setEnabled(false);
    importButton_->setEnabled(false);
    previewSummary_->setPlainText(tr("Import offer declined. No files were copied or modified."));
}

void ImportsPage::startImportRetain()
{
    if (!api_ || currentPreview_.isEmpty()
        || !currentPreview_.value(QStringLiteral("safe_to_import")).toBool()) {
        return;
    }
    const QString src = currentPreview_.value(QStringLiteral("source_path")).toString();
    const QString dst = currentPreview_.value(QStringLiteral("destination_path")).toString();
    const QMessageBox::StandardButton answer = QMessageBox::question(
        this,
        tr("Confirm Model Import"),
        tr("Copy this local model into Romy's managed store and verify its SHA-256 and format?\n\n"
           "Source (left untouched): %1\n"
           "Romy-owned destination: %2\n\n"
           "The original file will NOT be removed. After verification succeeds, you may "
           "separately choose whether to keep or remove the original.")
            .arg(src, dst),
        QMessageBox::Yes | QMessageBox::Cancel,
        QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) {
        return;
    }

    QJsonObject body;
    body.insert(QStringLiteral("provider"), currentPreview_.value(QStringLiteral("provider")).toString());
    body.insert(QStringLiteral("source_path"), src);
    if (!subdirEdit_->text().trimmed().isEmpty()) {
        body.insert(QStringLiteral("target_subdir"), subdirEdit_->text().trimmed());
    }
    body.insert(QStringLiteral("approved"), true);
    api_->postJson(QStringLiteral("manage/imports"), body);
}

void ImportsPage::removeSelectedSource()
{
    if (!api_) {
        return;
    }
    const QJsonObject imp = selectedImport();
    if (imp.isEmpty() || imp.value(QStringLiteral("status")).toString() != QStringLiteral("verified_retained")) {
        return;
    }
    const QString id = imp.value(QStringLiteral("id")).toString();
    const QString src = imp.value(QStringLiteral("source_path")).toString();
    const QString dst = imp.value(QStringLiteral("destination_path")).toString();
    const QString sha = imp.value(QStringLiteral("destination_sha256")).toString().left(16);

    const QMessageBox::StandardButton answer = QMessageBox::warning(
        this,
        tr("Confirm Separate Removal of Original File"),
        tr("Permanently remove the original external file?\n\n"
           "Original to remove:\n  %1\n\n"
           "Verified Romy-owned copy (kept):\n  %2\n  SHA-256: %3…\n\n"
           "Romy will re-verify the Romy-owned copy on disk right before deleting the original. "
           "If verification fails, nothing will be removed.")
            .arg(src, dst, sha),
        QMessageBox::Yes | QMessageBox::Cancel,
        QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) {
        return;
    }

    QJsonObject body;
    body.insert(QStringLiteral("approved"), true);
    body.insert(QStringLiteral("confirm_source_path"), src);
    api_->postJson(QStringLiteral("manage/imports/") + QString::fromUtf8(QUrl::toPercentEncoding(id))
                       + QStringLiteral("/remove-source"),
                   body);
}

void ImportsPage::verifyAllOwnership()
{
    if (!api_) {
        return;
    }
    statusLabel_->setText(tr("Running mechanical ownership verification (managed roots, SHA-256, headers)…"));
    api_->postJson(QStringLiteral("ownership/verify"), {});
}

void ImportsPage::attestSelectedRuntime()
{
    if (!api_) {
        return;
    }
    const QJsonObject rt = selectedRuntimeOwnership();
    if (rt.isEmpty()) {
        return;
    }
    const QString backendId = rt.value(QStringLiteral("backend_id")).toString();
    api_->postJson(QStringLiteral("ownership/runtimes/") + QString::fromUtf8(QUrl::toPercentEncoding(backendId))
                       + QStringLiteral("/attest"),
                   {});
}

void ImportsPage::handleResponse(const QString &endpoint, const QJsonObject &response)
{
    if (endpoint == QStringLiteral("manage/imports")) {
        if (response.contains(QStringLiteral("ownership"))) {
            imports_ = response.value(QStringLiteral("imports")).toArray();
            const QJsonObject own = response.value(QStringLiteral("ownership")).toObject();
            runtimes_ = own.value(QStringLiteral("runtimes")).toArray();
            records_ = own.value(QStringLiteral("records")).toArray();
            populateImportsTable();
            populateRuntimesTable();
            populateRecordsTable();

            bool hasActive = false;
            for (const QJsonValue &val : imports_) {
                const QString st = val.toObject().value(QStringLiteral("status")).toString();
                if (st == QStringLiteral("queued") || st == QStringLiteral("copying")
                    || st == QStringLiteral("verifying")) {
                    hasActive = true;
                    break;
                }
            }
            if (hasActive && !pollTimer_->isActive()) {
                pollTimer_->start();
            } else if (!hasActive && pollTimer_->isActive()) {
                pollTimer_->stop();
            }
        } else if (response.contains(QStringLiteral("import"))) {
            const QJsonObject imp = response.value(QStringLiteral("import")).toObject();
            statusLabel_->setText(tr("Import queued (%1). Copying and verifying; original left untouched.")
                                      .arg(imp.value(QStringLiteral("id")).toString()));
            currentPreview_ = {};
            declineButton_->setEnabled(false);
            importButton_->setEnabled(false);
            refresh();
        }
        return;
    }

    if (endpoint == QStringLiteral("manage/imports/preview")) {
        currentPreview_ = response.value(QStringLiteral("preview")).toObject();
        const bool safe = currentPreview_.value(QStringLiteral("safe_to_import")).toBool();
        const QJsonObject insp = currentPreview_.value(QStringLiteral("inspection")).toObject();
        QStringList lines;
        lines << tr("Format: %1  (%2)")
                     .arg(currentPreview_.value(QStringLiteral("format")).toString(),
                          formatByteSize(static_cast<qint64>(
                              currentPreview_.value(QStringLiteral("source_size_bytes")).toDouble())));
        const QString detail = insp.value(QStringLiteral("detail")).toString();
        if (!detail.isEmpty()) {
            lines << tr("Inspection: %1").arg(detail);
        }
        lines << tr("Romy-owned destination: %1")
                     .arg(currentPreview_.value(QStringLiteral("destination_path")).toString());
        const QJsonArray warnings = currentPreview_.value(QStringLiteral("warnings")).toArray();
        for (const QJsonValue &w : warnings) {
            lines << tr("Warning: %1").arg(w.toString());
        }
        lines << currentPreview_.value(QStringLiteral("policy_note")).toString();
        previewSummary_->setPlainText(lines.join(QLatin1Char('\n')));
        declineButton_->setEnabled(true);
        importButton_->setEnabled(safe);
        statusLabel_->setText(safe ? tr("Import preview ready. Choose Decline or Import & Keep Original.")
                                   : tr("Import blocked by safety check (see preview warnings)."));
        return;
    }

    if (endpoint == QStringLiteral("manage/imports/decline")) {
        statusLabel_->setText(tr("Decline recorded in Manage ownership ledger."));
        refresh();
        return;
    }

    if (endpoint.startsWith(QStringLiteral("manage/imports/"))
        && endpoint.endsWith(QStringLiteral("/remove-source"))) {
        statusLabel_->setText(tr("Original file removed after re-verification of Romy-owned copy."));
        refresh();
        return;
    }

    if (endpoint == QStringLiteral("ownership/verify")) {
        const QJsonObject ver = response.value(QStringLiteral("verification")).toObject();
        statusLabel_->setText(
            tr("Ownership verification complete: %1 verified, %2 failed, %3 legacy unattested runtime(s).")
                .arg(ver.value(QStringLiteral("verified")).toInt())
                .arg(ver.value(QStringLiteral("failed")).toInt())
                .arg(ver.value(QStringLiteral("legacy_unattested")).toInt()));
        refresh();
        return;
    }

    if (endpoint.startsWith(QStringLiteral("ownership/runtimes/"))
        && endpoint.endsWith(QStringLiteral("/attest"))) {
        const QJsonObject rt = response.value(QStringLiteral("runtime")).toObject();
        statusLabel_->setText(tr("Runtime %1 attested: %2")
                                  .arg(rt.value(QStringLiteral("backend_id")).toString(),
                                       rt.value(QStringLiteral("status")).toString()));
        refresh();
        return;
    }
}

void ImportsPage::handleFailure(const QString &endpoint, const QString &message)
{
    if (endpoint.startsWith(QStringLiteral("manage/imports"))
        || endpoint.startsWith(QStringLiteral("ownership"))) {
        statusLabel_->setText(tr("Error (%1): %2").arg(endpoint, message));
        if (endpoint == QStringLiteral("manage/imports/preview")) {
            previewSummary_->setPlainText(tr("Preview failed: %1").arg(message));
        }
    }
}

void ImportsPage::populateImportsTable()
{
    importsTable_->setRowCount(imports_.size());
    for (int row = 0; row < imports_.size(); ++row) {
        const QJsonObject imp = imports_.at(row).toObject();
        auto *idItem = makeItem(imp.value(QStringLiteral("id")).toString());
        idItem->setData(Qt::UserRole, row);
        importsTable_->setItem(row, 0, idItem);
        importsTable_->setItem(row, 1, makeItem(imp.value(QStringLiteral("provider")).toString()));
        importsTable_->setItem(row, 2, makeItem(imp.value(QStringLiteral("format")).toString()));
        importsTable_->setItem(row, 3, makeItem(imp.value(QStringLiteral("status")).toString()));
        importsTable_->setItem(row, 4, makeItem(imp.value(QStringLiteral("destination_path")).toString()));
        importsTable_->setItem(row, 5, makeItem(imp.value(QStringLiteral("source_path")).toString()));
        QString msg = imp.value(QStringLiteral("message")).toString();
        const QString err = imp.value(QStringLiteral("error")).toString();
        if (!err.isEmpty()) {
            msg = err;
        }
        importsTable_->setItem(row, 6, makeItem(msg));
    }
    updateImportButtons();
}

void ImportsPage::populateRuntimesTable()
{
    runtimesTable_->setRowCount(runtimes_.size());
    for (int row = 0; row < runtimes_.size(); ++row) {
        const QJsonObject rt = runtimes_.at(row).toObject();
        auto *idItem = makeItem(rt.value(QStringLiteral("backend_id")).toString());
        idItem->setData(Qt::UserRole, row);
        runtimesTable_->setItem(row, 0, idItem);
        runtimesTable_->setItem(row, 1, makeItem(rt.value(QStringLiteral("provider")).toString()));
        runtimesTable_->setItem(row, 2, makeItem(rt.value(QStringLiteral("management")).toString()));
        runtimesTable_->setItem(row, 3, makeItem(rt.value(QStringLiteral("status")).toString()));
        const QString store = rt.value(QStringLiteral("store_path")).toString();
        runtimesTable_->setItem(row, 4, makeItem(store.isEmpty() ? tr("—") : store));
        runtimesTable_->setItem(row, 5, makeItem(rt.value(QStringLiteral("detail")).toString()));
    }
    updateRuntimeButtons();
}

void ImportsPage::populateRecordsTable()
{
    recordsTable_->setRowCount(records_.size());
    for (int row = 0; row < records_.size(); ++row) {
        const QJsonObject rec = records_.at(row).toObject();
        recordsTable_->setItem(row, 0, makeItem(rec.value(QStringLiteral("id")).toString()));
        recordsTable_->setItem(row, 1, makeItem(rec.value(QStringLiteral("resource_kind")).toString()));
        recordsTable_->setItem(row, 2, makeItem(rec.value(QStringLiteral("provider")).toString()));
        recordsTable_->setItem(row, 3, makeItem(rec.value(QStringLiteral("origin_kind")).toString()));
        recordsTable_->setItem(row, 4, makeItem(rec.value(QStringLiteral("source_disposition")).toString()));
        recordsTable_->setItem(row, 5, makeItem(rec.value(QStringLiteral("target_path")).toString()));
        recordsTable_->setItem(row, 6, makeItem(rec.value(QStringLiteral("verified_at")).toString()));
    }
}

QJsonObject ImportsPage::selectedImport() const
{
    if (!importsTable_ || importsTable_->currentRow() < 0) {
        return {};
    }
    const int idx = importsTable_->currentRow();
    return (idx >= 0 && idx < imports_.size()) ? imports_.at(idx).toObject() : QJsonObject{};
}

QJsonObject ImportsPage::selectedRuntimeOwnership() const
{
    if (!runtimesTable_ || runtimesTable_->currentRow() < 0) {
        return {};
    }
    const int idx = runtimesTable_->currentRow();
    return (idx >= 0 && idx < runtimes_.size()) ? runtimes_.at(idx).toObject() : QJsonObject{};
}

void ImportsPage::updateImportButtons()
{
    const QJsonObject imp = selectedImport();
    const bool canRemove = !imp.isEmpty()
        && imp.value(QStringLiteral("status")).toString() == QStringLiteral("verified_retained");
    removeSourceButton_->setEnabled(canRemove);
}

void ImportsPage::updateRuntimeButtons()
{
    const QJsonObject rt = selectedRuntimeOwnership();
    const bool isManaged = !rt.isEmpty()
        && rt.value(QStringLiteral("management")).toString() == QStringLiteral("managed");
    attestRuntimeButton_->setEnabled(isManaged);
}
