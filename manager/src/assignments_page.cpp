#include "assignments_page.h"
#include <QComboBox>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFormLayout>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QLabel>
#include <QMessageBox>
#include <QPushButton>
#include <QStringList>
#include <QTableWidget>
#include <QTableWidgetItem>
#include <QUrl>
#include <QVBoxLayout>

namespace {
QTableWidgetItem *item(const QString &text)
{
    auto *cell = new QTableWidgetItem(text);
    cell->setFlags(cell->flags() & ~Qt::ItemIsEditable);
    return cell;
}
QString joined(const QJsonArray &values)
{
    QStringList result;
    for (const auto &value : values) if (!value.toString().isEmpty()) result << value.toString();
    return result.join(QStringLiteral(", "));
}
}

AssignmentsPage::AssignmentsPage(CoreApiClient *api, QWidget *parent)
    : QWidget(parent), api_(api)
{
    auto *layout = new QVBoxLayout(this);
    layout->setContentsMargins(8, 8, 8, 8);
    layout->setSpacing(8);
    auto *intro = new QLabel(tr("Assign installed models to Romy functions on Romy-managed runtimes."), this);
    intro->setObjectName(QStringLiteral("pageSubtitle"));
    intro->setWordWrap(true);
    layout->addWidget(intro);
    table_ = new QTableWidget(this);
    table_->setColumnCount(5);
    table_->setHorizontalHeaderLabels({tr("Function"), tr("Required modalities"), tr("Backend"), tr("Model"), tr("Source")});
    table_->setSelectionBehavior(QAbstractItemView::SelectRows);
    table_->setSelectionMode(QAbstractItemView::SingleSelection);
    table_->setEditTriggers(QAbstractItemView::NoEditTriggers);
    table_->setAlternatingRowColors(true);
    table_->verticalHeader()->hide();
    table_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::Stretch);
    layout->addWidget(table_, 1);
    auto *actions = new QHBoxLayout;
    auto *assign = new QPushButton(tr("Assign / change…"), this);
    auto *clear = new QPushButton(tr("Clear assignment…"), this);
    clear->setObjectName(QStringLiteral("dangerBtn"));
    auto *reload = new QPushButton(tr("Refresh"), this);
    actions->addWidget(assign); actions->addWidget(clear); actions->addStretch(); actions->addWidget(reload);
    layout->addLayout(actions);
    status_ = new QLabel(tr("Not loaded"), this);
    status_->setObjectName(QStringLiteral("pageSubtitle"));
    status_->setWordWrap(true);
    layout->addWidget(status_);
    connect(assign, &QPushButton::clicked, this, &AssignmentsPage::assignSelected);
    connect(clear, &QPushButton::clicked, this, &AssignmentsPage::clearSelected);
    connect(reload, &QPushButton::clicked, this, &AssignmentsPage::refresh);
    connect(api_, &CoreApiClient::requestSucceeded, this, &AssignmentsPage::handleResponse);
    connect(api_, &CoreApiClient::requestFailed, this, &AssignmentsPage::handleFailure);
}
void AssignmentsPage::refresh()
{
    status_->setText(tr("Loading capability assignments and installed inventory…"));
    api_->getJson(QStringLiteral("models/assignments"));
    api_->getJson(QStringLiteral("backends"));
    api_->getJson(QStringLiteral("runtime"));
    api_->getJson(QStringLiteral("models"));
}
void AssignmentsPage::handleResponse(const QString &endpoint, const QJsonObject &response)
{
    if (endpoint == QStringLiteral("models/assignments")) {
        capabilities_ = response.value(QStringLiteral("capabilities")).toArray();
        assignments_ = response.value(QStringLiteral("assignments")).toObject();
        populate();
    } else if (endpoint == QStringLiteral("backends")) {
        backends_ = response.value(QStringLiteral("backends")).toArray();
        populate();
    } else if (endpoint == QStringLiteral("runtime")) {
        runtimeProviders_ = response.value(QStringLiteral("runtime")).toObject()
                                .value(QStringLiteral("providers")).toArray();
        populate();
    } else if (endpoint == QStringLiteral("models")) {
        inventory_ = response.value(QStringLiteral("backends")).toArray();
    } else if (endpoint.startsWith(QStringLiteral("models/assignments/"))) {
        status_->setText(tr("Core saved the assignment change."));
        refresh();
    }
}
void AssignmentsPage::handleFailure(const QString &endpoint, const QString &message)
{
    if (endpoint == QStringLiteral("models/assignments") || endpoint == QStringLiteral("backends")
        || endpoint == QStringLiteral("runtime") || endpoint == QStringLiteral("models")) {
        status_->setText(tr("Could not load assignment data: %1").arg(message));
    } else if (endpoint.startsWith(QStringLiteral("models/assignments/"))) {
        QMessageBox::warning(this, tr("Assignment rejected by Core"), message);
        status_->setText(tr("Core rejected the change: %1").arg(message));
    }
}
bool AssignmentsPage::isBackendManaged(const QString &backendId) const
{
    if (backendId.isEmpty()) return false;
    for (const auto &value : runtimeProviders_) {
        const auto runtime = value.toObject();
        if (runtime.value(QStringLiteral("backend_id")).toString() == backendId) {
            return runtime.value(QStringLiteral("management")).toString()
                == QStringLiteral("managed");
        }
    }
    return false;
}

void AssignmentsPage::populate()
{
    if (capabilities_.isEmpty()) return;
    table_->setRowCount(0);
    for (const auto &value : capabilities_) {
        const auto cap = value.toObject();
        const QString id = cap.value(QStringLiteral("id")).toString();
        const auto assignment = assignments_.value(id).toObject();
        const QString backendId = assignment.value(QStringLiteral("backend_id")).toString();
        QString backendLabel = backendId.isEmpty() ? tr("Not assigned") : backendId;
        for (const auto &b : backends_) {
            const auto backend = b.toObject();
            if (backend.value(QStringLiteral("id")).toString() == backendId) {
                backendLabel = backend.value(QStringLiteral("display_label")).toString(
                    backend.value(QStringLiteral("name")).toString(backendId))
                    + QStringLiteral(" (") + backendId + QLatin1Char(')');
                if (!isBackendManaged(backendId)) {
                    backendLabel += tr(" — external; import only");
                }
            }
        }
        const int row = table_->rowCount();
        table_->insertRow(row);
        auto *name = item(cap.value(QStringLiteral("name")).toString(id));
        name->setData(Qt::UserRole, id);
        name->setToolTip(cap.value(QStringLiteral("description")).toString());
        table_->setItem(row, 0, name);
        table_->setItem(row, 1, item(joined(cap.value(QStringLiteral("modalities")).toArray())));
        table_->setItem(row, 2, item(backendLabel));
        table_->setItem(row, 3, item(assignment.value(QStringLiteral("model")).toString(tr("— Not assigned —"))));
        table_->setItem(row, 4, item(assignment.value(QStringLiteral("source")).toString(assignments_.contains(id) ? tr("Configured") : tr("None"))));
    }
    status_->setText(tr("%1 capabilities loaded. Core enforces assignment compatibility.").arg(capabilities_.size()));
}
void AssignmentsPage::assignSelected()
{
    const int row = table_->currentRow();
    if (row < 0 || !table_->item(row, 0)) {
        QMessageBox::information(this, tr("Select a function"), tr("Select a capability first."));
        return;
    }
    const QString capabilityId = table_->item(row, 0)->data(Qt::UserRole).toString();
    QJsonObject capability;
    for (const auto &v : capabilities_)
        if (v.toObject().value(QStringLiteral("id")).toString() == capabilityId) capability = v.toObject();
    QDialog dialog(this);
    dialog.setWindowTitle(tr("Assign model — %1").arg(capability.value(QStringLiteral("name")).toString()));
    auto *layout = new QVBoxLayout(&dialog);
    auto *form = new QFormLayout;
    auto *backend = new QComboBox(&dialog);
    auto *model = new QComboBox(&dialog);
    for (const auto &v : backends_) {
        const auto b = v.toObject();
        if (b.value(QStringLiteral("enabled")).toBool()) {
            const QString id = b.value(QStringLiteral("id")).toString();
            if (!isBackendManaged(id)) continue;
            backend->addItem(
                b.value(QStringLiteral("display_label")).toString(b.value(QStringLiteral("name")).toString(id))
                    + QStringLiteral(" (") + id + QLatin1Char(')'),
                id);
        }
    }
    auto loadModels = [this, backend, model]() {
        model->clear();
        const QString backendId = backend->currentData().toString();
        for (const auto &v : inventory_) {
            const auto result = v.toObject();
            if (result.value(QStringLiteral("backend")).toObject().value(QStringLiteral("id")).toString() != backendId) continue;
            const QString error = result.value(QStringLiteral("error")).toString();
            if (!error.isEmpty()) { model->addItem(tr("Inventory unavailable: %1").arg(error), QString()); continue; }
            for (const auto &mv : result.value(QStringLiteral("models")).toArray()) {
                const auto m = mv.toObject();
                const QString id = m.value(QStringLiteral("model")).toString(m.value(QStringLiteral("name")).toString());
                if (!id.isEmpty()) model->addItem(id, id);
            }
        }
        if (model->count() == 0) model->addItem(tr("No installed models"), QString());
    };
    connect(backend, qOverload<int>(&QComboBox::currentIndexChanged), &dialog, [loadModels](int) { loadModels(); });
    loadModels();
    form->addRow(tr("Backend"), backend);
    form->addRow(tr("Installed model"), model);
    layout->addWidget(new QLabel(tr("Required modalities: %1. Core validates the selected model.").arg(joined(capability.value(QStringLiteral("modalities")).toArray())), &dialog));
    layout->addLayout(form);
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Save | QDialogButtonBox::Cancel, &dialog);
    layout->addWidget(buttons);
    connect(buttons, &QDialogButtonBox::accepted, &dialog, &QDialog::accept);
    connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
    if (backend->count() == 0) { QMessageBox::information(this, tr("No enabled backends"), tr("Enable a backend first.")); return; }
    if (dialog.exec() != QDialog::Accepted) return;
    if (backend->currentData().toString().isEmpty()
        || !isBackendManaged(backend->currentData().toString())
        || model->currentData().toString().isEmpty()) {
        QMessageBox::warning(this, tr("Select an installed model"), tr("Choose a backend with an installed model."));
        return;
    }
    api_->putJson(QStringLiteral("models/assignments/") + QString::fromUtf8(QUrl::toPercentEncoding(capabilityId)),
        QJsonObject{{QStringLiteral("backend_id"), backend->currentData().toString()}, {QStringLiteral("model"), model->currentData().toString()}});
}
void AssignmentsPage::clearSelected()
{
    const int row = table_->currentRow();
    if (row < 0 || !table_->item(row, 0)) {
        QMessageBox::information(this, tr("Select a function"), tr("Select a capability first."));
        return;
    }
    const QString id = table_->item(row, 0)->data(Qt::UserRole).toString();
    if (!assignments_.contains(id)) return;
    if (QMessageBox::question(this, tr("Clear assignment"), tr("Clear the model assignment for '%1'?").arg(table_->item(row, 0)->text()),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel) == QMessageBox::Yes)
        api_->deleteJson(QStringLiteral("models/assignments/") + QString::fromUtf8(QUrl::toPercentEncoding(id)));
}
