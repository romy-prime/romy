#include "runtime_page.h"

#include <QCheckBox>
#include <QDateTime>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFormLayout>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QLocale>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QTableWidget>
#include <QTableWidgetItem>
#include <QUrl>
#include <QVBoxLayout>

namespace {

QTableWidgetItem *readOnlyCell(const QString &value)
{
    auto *item = new QTableWidgetItem(value);
    item->setFlags(item->flags() & ~Qt::ItemIsEditable);
    return item;
}

QString joinedArguments(const QJsonArray &arguments)
{
    QStringList values;
    for (const QJsonValue &value : arguments) {
        values.append(value.toString());
    }
    return values.join(QLatin1Char('\n'));
}

QString environmentText(const QJsonObject &environment)
{
    QStringList values;
    for (auto it = environment.begin(); it != environment.end(); ++it) {
        values.append(it.key() + QLatin1Char('=') + it.value().toString());
    }
    return values.join(QLatin1Char('\n'));
}

QString encodedPathSegment(const QString &value)
{
    return QString::fromLatin1(QUrl::toPercentEncoding(value));
}

} // namespace

RuntimePage::RuntimePage(CoreApiClient *api, QWidget *parent)
    : QWidget(parent), api_(api)
{
    auto *layout = new QVBoxLayout(this);

    auto *intro = new QLabel(
        tr("Romy supervises only provider processes it explicitly starts. External "
           "registrations are shown for awareness and never receive lifecycle controls. "
           "Runtime configuration changes are accepted by Core only when the managed "
           "process is stopped."),
        this);
    intro->setWordWrap(true);
    layout->addWidget(intro);

    modeLabel_ = new QLabel(tr("Runtime mode: not loaded"), this);
    modeLabel_->setWordWrap(true);
    layout->addWidget(modeLabel_);

    table_ = new QTableWidget(this);
    table_->setColumnCount(9);
    table_->setHorizontalHeaderLabels({
        tr("Backend"), tr("Provider"), tr("Ownership"), tr("State"), tr("PID"),
        tr("Endpoint"), tr("Executable"), tr("Auto-start"), tr("Log path")
    });
    table_->setSelectionBehavior(QAbstractItemView::SelectRows);
    table_->setSelectionMode(QAbstractItemView::SingleSelection);
    table_->setEditTriggers(QAbstractItemView::NoEditTriggers);
    table_->setAlternatingRowColors(true);
    table_->verticalHeader()->setVisible(false);
    table_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::Stretch);
    table_->horizontalHeader()->setSectionResizeMode(6, QHeaderView::Stretch);
    table_->horizontalHeader()->setSectionResizeMode(7, QHeaderView::ResizeToContents);
    table_->horizontalHeader()->setSectionResizeMode(8, QHeaderView::Stretch);
    layout->addWidget(table_, 2);

    auto *actions = new QHBoxLayout;
    startButton_ = new QPushButton(tr("Start managed runtime…"), this);
    stopButton_ = new QPushButton(tr("Stop managed runtime…"), this);
    editButton_ = new QPushButton(tr("Edit registration…"), this);
    removeButton_ = new QPushButton(tr("Remove registration…"), this);
    auto *refreshButton = new QPushButton(tr("Refresh"), this);
    actions->addWidget(startButton_);
    actions->addWidget(stopButton_);
    actions->addWidget(editButton_);
    actions->addWidget(removeButton_);
    actions->addStretch(1);
    actions->addWidget(refreshButton);
    layout->addLayout(actions);

    details_ = new QPlainTextEdit(this);
    details_->setReadOnly(true);
    details_->setPlaceholderText(tr("Select a runtime to inspect its process status and saved configuration."));
    details_->setMaximumBlockCount(300);
    details_->setMinimumHeight(150);
    layout->addWidget(details_, 1);

    statusLabel_ = new QLabel(tr("Runtime information has not been loaded."), this);
    statusLabel_->setWordWrap(true);
    layout->addWidget(statusLabel_);

    connect(refreshButton, &QPushButton::clicked, this, &RuntimePage::refresh);
    connect(startButton_, &QPushButton::clicked, this, &RuntimePage::startSelected);
    connect(stopButton_, &QPushButton::clicked, this, &RuntimePage::stopSelected);
    connect(editButton_, &QPushButton::clicked, this, &RuntimePage::editSelectedRegistration);
    connect(removeButton_, &QPushButton::clicked, this, &RuntimePage::removeSelectedRegistration);
    connect(table_, &QTableWidget::itemSelectionChanged, this, [this]() {
        updateActions();
        showSelectedDetails();
    });
    connect(api_, &CoreApiClient::requestSucceeded,
            this, &RuntimePage::handleResponse);
    connect(api_, &CoreApiClient::requestFailed,
            this, &RuntimePage::handleFailure);

    updateActions();
}

void RuntimePage::refresh()
{
    haveStatus_ = false;
    haveSettings_ = false;
    statusLabel_->setText(tr("Loading runtime status and saved registrations…"));
    api_->getJson(QStringLiteral("runtime"));
    api_->getJson(QStringLiteral("runtime/settings"));
}

void RuntimePage::handleResponse(const QString &endpoint, const QJsonObject &response)
{
    if (endpoint == QStringLiteral("runtime")) {
        runtimeStatus_ = response.value(QStringLiteral("runtime")).toObject();
        haveStatus_ = true;
        populate();
        return;
    }

    if (endpoint == QStringLiteral("runtime/settings")) {
        runtimeSettings_ = response.value(QStringLiteral("settings")).toObject();
        haveSettings_ = true;
        populate();
        return;
    }

    if (endpoint == QStringLiteral("runtime/providers")
        || endpoint.startsWith(QStringLiteral("runtime/providers/"))) {
        statusLabel_->setText(tr("Core accepted the runtime operation. Refreshing status…"));
        refresh();
    }
}

void RuntimePage::handleFailure(const QString &endpoint, const QString &message)
{
    if (endpoint == QStringLiteral("runtime")
        || endpoint == QStringLiteral("runtime/settings")) {
        statusLabel_->setText(tr("Could not load runtime information: %1").arg(message));
        return;
    }

    if (endpoint == QStringLiteral("runtime/providers")
        || endpoint.startsWith(QStringLiteral("runtime/providers/"))) {
        statusLabel_->setText(tr("Runtime operation failed: %1").arg(message));
        QMessageBox::warning(this, tr("Runtime operation failed"), message);
        refresh();
    }
}

void RuntimePage::populate()
{
    if (!haveStatus_ || !haveSettings_) {
        return;
    }

    const QString mode = runtimeStatus_.value(QStringLiteral("mode")).toString(
        runtimeSettings_.value(QStringLiteral("mode")).toString(tr("unknown")));
    const QJsonObject identity = runtimeStatus_.value(QStringLiteral("identity")).toObject();
    QString identityText = identity.value(QStringLiteral("username")).toString();
    const QString uid = identity.value(QStringLiteral("uid")).toString();
    if (!uid.isEmpty()) {
        identityText += tr(" (UID %1)").arg(uid);
    }
    modeLabel_->setText(identityText.isEmpty()
        ? tr("Runtime mode: %1").arg(mode)
        : tr("Runtime mode: %1 · Core identity: %2").arg(mode, identityText));

    const QJsonArray statuses = runtimeStatus_.value(QStringLiteral("providers")).toArray();
    const QJsonArray registrations = runtimeSettings_.value(QStringLiteral("providers")).toArray();
    table_->setRowCount(0);

    for (const QJsonValue &statusValue : statuses) {
        const QJsonObject status = statusValue.toObject();
        const QString backendId = status.value(QStringLiteral("backend_id")).toString();
        QJsonObject registration;
        for (const QJsonValue &registrationValue : registrations) {
            const QJsonObject candidate = registrationValue.toObject();
            if (candidate.value(QStringLiteral("backend_id")).toString() == backendId) {
                registration = candidate;
                break;
            }
        }

        const QString management = status.value(QStringLiteral("management")).toString(
            registration.value(QStringLiteral("management")).toString(QStringLiteral("external")));
        const QString state = status.value(QStringLiteral("state")).toString(tr("unknown"));
        const QString executable = management == QStringLiteral("managed")
            ? registration.value(QStringLiteral("executable")).toString(tr("Not configured"))
            : tr("Not available");
        const QString logPath = status.value(QStringLiteral("log_path")).toString(
            registration.value(QStringLiteral("log_path")).toString());
        const int row = table_->rowCount();
        table_->insertRow(row);

        auto *backendCell = readOnlyCell(status.value(QStringLiteral("name")).toString(backendId));
        backendCell->setData(Qt::UserRole, backendId);
        backendCell->setData(Qt::UserRole + 1, management);
        backendCell->setData(Qt::UserRole + 2, state);
        table_->setItem(row, 0, backendCell);
        table_->setItem(row, 1, readOnlyCell(status.value(QStringLiteral("provider")).toString()));
        table_->setItem(row, 2, readOnlyCell(management == QStringLiteral("managed")
            ? tr("Romy-managed") : tr("External — read only")));
        table_->setItem(row, 3, readOnlyCell(state));
        const int pid = status.value(QStringLiteral("pid")).toInt();
        table_->setItem(row, 4, readOnlyCell(pid > 0 ? QString::number(pid) : QStringLiteral("—")));
        table_->setItem(row, 5, readOnlyCell(status.value(QStringLiteral("base_url")).toString()));
        table_->setItem(row, 6, readOnlyCell(executable));
        table_->setItem(row, 7, readOnlyCell(
            registration.value(QStringLiteral("auto_start")).toBool() ? tr("Yes") : tr("No")));
        table_->setItem(row, 8, readOnlyCell(
            logPath.isEmpty() ? (management == QStringLiteral("managed")
                ? tr("Default / not reported") : tr("Not inspected")) : logPath));

        if (management != QStringLiteral("managed")) {
            table_->item(row, 2)->setToolTip(
                tr("External service. Romy does not inspect, start, stop or remove it."));
        }
    }

    statusLabel_->setText(tr("%1 backend runtime records loaded. External entries have no lifecycle actions.")
        .arg(statuses.size()));
    if (table_->rowCount() > 0 && table_->currentRow() < 0) {
        table_->selectRow(0);
    } else {
        updateActions();
        showSelectedDetails();
    }
}

QString RuntimePage::selectedBackendId() const
{
    const int row = table_->currentRow();
    if (row < 0 || !table_->item(row, 0)) {
        return {};
    }
    return table_->item(row, 0)->data(Qt::UserRole).toString();
}

QJsonObject RuntimePage::selectedStatus() const
{
    const QString backendId = selectedBackendId();
    for (const QJsonValue &value : runtimeStatus_.value(QStringLiteral("providers")).toArray()) {
        const QJsonObject status = value.toObject();
        if (status.value(QStringLiteral("backend_id")).toString() == backendId) {
            return status;
        }
    }
    return {};
}

QJsonObject RuntimePage::selectedRegistration() const
{
    const QString backendId = selectedBackendId();
    for (const QJsonValue &value : runtimeSettings_.value(QStringLiteral("providers")).toArray()) {
        const QJsonObject registration = value.toObject();
        if (registration.value(QStringLiteral("backend_id")).toString() == backendId) {
            return registration;
        }
    }
    return {};
}

void RuntimePage::updateActions()
{
    const int row = table_ ? table_->currentRow() : -1;
    const bool selected = row >= 0 && table_->item(row, 0);
    const QString management = selected
        ? table_->item(row, 0)->data(Qt::UserRole + 1).toString() : QString();
    const QString state = selected
        ? table_->item(row, 0)->data(Qt::UserRole + 2).toString() : QString();
    const bool registrationManaged = selected
        && selectedRegistration().value(QStringLiteral("management")).toString()
            == QStringLiteral("managed");
    const bool managed = selected && management == QStringLiteral("managed")
        && registrationManaged;
    const bool busy = state == QStringLiteral("running") || state == QStringLiteral("starting");

    startButton_->setEnabled(managed && !busy);
    stopButton_->setEnabled(managed && state == QStringLiteral("running"));
    editButton_->setEnabled(managed && !busy && !selectedRegistration().isEmpty());
    removeButton_->setEnabled(managed && !busy && !selectedRegistration().isEmpty());
}

void RuntimePage::showSelectedDetails()
{
    const QJsonObject status = selectedStatus();
    const QJsonObject registration = selectedRegistration();
    if (status.isEmpty()) {
        details_->clear();
        return;
    }

    QStringList lines;
    lines << tr("Backend: %1").arg(status.value(QStringLiteral("backend_id")).toString());
    lines << tr("State: %1").arg(status.value(QStringLiteral("state")).toString());
    const QString detail = status.value(QStringLiteral("detail")).toString();
    if (!detail.isEmpty()) {
        lines << tr("Core detail: %1").arg(detail);
    }
    const QString startedAt = status.value(QStringLiteral("started_at")).toString();
    if (!startedAt.isEmpty()) {
        const QDateTime started = QDateTime::fromString(startedAt, Qt::ISODateWithMs);
        lines << tr("Started: %1").arg(started.isValid()
            ? QLocale().toString(started.toLocalTime(), QLocale::LongFormat) : startedAt);
    }
    if (!registration.isEmpty()
        && registration.value(QStringLiteral("management")).toString() == QStringLiteral("managed")) {
        lines << QString();
        lines << tr("Saved managed-runtime registration:");
        lines << tr("Executable: %1").arg(registration.value(QStringLiteral("executable")).toString());
        lines << tr("Working directory: %1").arg(
            registration.value(QStringLiteral("working_directory")).toString(tr("Not set")));
        lines << tr("Log path: %1").arg(
            registration.value(QStringLiteral("log_path")).toString(tr("Core default")));
        lines << tr("Auto-start: %1").arg(
            registration.value(QStringLiteral("auto_start")).toBool() ? tr("Yes") : tr("No"));
        lines << tr("Arguments:");
        const QString args = joinedArguments(registration.value(QStringLiteral("args")).toArray());
        lines << (args.isEmpty() ? tr("(provider default arguments)") : args);
        lines << tr("Environment overrides (allowlisted by Core):");
        const QString environment = environmentText(
            registration.value(QStringLiteral("environment")).toObject());
        lines << (environment.isEmpty() ? tr("(none)") : environment);
    } else {
        lines << QString();
        lines << tr("No Romy-managed runtime registration. This entry is external/read-only.");
    }
    details_->setPlainText(lines.join(QLatin1Char('\n')));
}

void RuntimePage::startSelected()
{
    const QJsonObject status = selectedStatus();
    const QString backendId = selectedBackendId();
    if (backendId.isEmpty() || status.value(QStringLiteral("management")).toString()
            != QStringLiteral("managed")
        || selectedRegistration().value(QStringLiteral("management")).toString()
            != QStringLiteral("managed")) {
        return;
    }

    const QString name = status.value(QStringLiteral("name")).toString(backendId);
    const auto answer = QMessageBox::warning(
        this, tr("Start managed runtime"),
        tr("Ask Romy Core to start '%1' (%2)?\n\n"
           "Core launches only the executable in this managed registration and waits "
           "for the configured endpoint to become ready. If the endpoint is already "
           "responding, Core refuses to adopt or stop that existing process.")
            .arg(name, backendId),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) {
        return;
    }
    statusLabel_->setText(tr("Requesting managed runtime start…"));
    api_->postJson(QStringLiteral("runtime/providers/") + encodedPathSegment(backendId)
                       + QStringLiteral("/start"), {});
}

void RuntimePage::stopSelected()
{
    const QJsonObject status = selectedStatus();
    const QString backendId = selectedBackendId();
    if (backendId.isEmpty() || status.value(QStringLiteral("management")).toString()
            != QStringLiteral("managed")
        || selectedRegistration().value(QStringLiteral("management")).toString()
            != QStringLiteral("managed")
        || status.value(QStringLiteral("state")).toString() != QStringLiteral("running")) {
        return;
    }

    const auto answer = QMessageBox::warning(
        this, tr("Stop managed runtime"),
        tr("Ask Romy Core to stop its managed process for '%1'?\n\n"
           "Clients using this provider endpoint will lose access until it is started again. "
           "Core signals only the process it launched; it never signals an external process.")
            .arg(backendId),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) {
        return;
    }
    statusLabel_->setText(tr("Requesting managed runtime stop…"));
    api_->postJson(QStringLiteral("runtime/providers/") + encodedPathSegment(backendId)
                       + QStringLiteral("/stop"), {});
}

void RuntimePage::editSelectedRegistration()
{
    const QString backendId = selectedBackendId();
    const QJsonObject status = selectedStatus();
    const QJsonObject registration = selectedRegistration();
    if (backendId.isEmpty()
        || status.value(QStringLiteral("management")).toString() != QStringLiteral("managed")
        || registration.value(QStringLiteral("management")).toString() != QStringLiteral("managed")
        || status.value(QStringLiteral("state")).toString() == QStringLiteral("running")
        || status.value(QStringLiteral("state")).toString() == QStringLiteral("starting")) {
        return;
    }

    QDialog dialog(this);
    dialog.setWindowTitle(tr("Edit managed runtime — %1").arg(backendId));
    dialog.setMinimumWidth(620);
    auto *form = new QFormLayout(&dialog);

    auto *executableEdit = new QLineEdit(
        registration.value(QStringLiteral("executable")).toString(), &dialog);
    auto *workingDirectoryEdit = new QLineEdit(
        registration.value(QStringLiteral("working_directory")).toString(), &dialog);
    auto *logPathEdit = new QLineEdit(
        registration.value(QStringLiteral("log_path")).toString(), &dialog);
    auto *argsEdit = new QPlainTextEdit(&dialog);
    argsEdit->setPlaceholderText(tr("One argument per line. Leave empty for the provider default."));
    argsEdit->setPlainText(joinedArguments(registration.value(QStringLiteral("args")).toArray()));
    auto *environmentEdit = new QPlainTextEdit(&dialog);
    environmentEdit->setPlaceholderText(tr("KEY=VALUE, one override per line. Core enforces its environment allowlist."));
    environmentEdit->setPlainText(environmentText(
        registration.value(QStringLiteral("environment")).toObject()));
    auto *autoStartCheck = new QCheckBox(tr("Start this runtime when Romy Core starts"), &dialog);
    autoStartCheck->setChecked(registration.value(QStringLiteral("auto_start")).toBool());

    auto *note = new QLabel(
        tr("This edits only the existing Romy-managed registration. Core validates the "
           "executable, endpoint, process identity and environment allowlist. Stop the "
           "runtime before saving. External registrations cannot be edited here."),
        &dialog);
    note->setWordWrap(true);

    form->addRow(tr("Executable"), executableEdit);
    form->addRow(tr("Working directory"), workingDirectoryEdit);
    form->addRow(tr("Log file"), logPathEdit);
    form->addRow(tr("Arguments (one per line)"), argsEdit);
    form->addRow(tr("Environment overrides"), environmentEdit);
    form->addRow(QString(), autoStartCheck);
    form->addRow(note);

    auto *buttons = new QDialogButtonBox(
        QDialogButtonBox::Save | QDialogButtonBox::Cancel, &dialog);
    form->addRow(buttons);
    connect(buttons, &QDialogButtonBox::accepted, &dialog, &QDialog::accept);
    connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);

    if (dialog.exec() != QDialog::Accepted) {
        return;
    }

    const QString executable = executableEdit->text().trimmed();
    if (executable.isEmpty()) {
        QMessageBox::warning(this, tr("Executable required"),
                             tr("A managed runtime must have an executable path or name."));
        return;
    }

    QJsonArray arguments;
    const QStringList argumentLines = argsEdit->toPlainText().split(QLatin1Char('\n'));
    for (const QString &line : argumentLines) {
        if (!line.trimmed().isEmpty()) {
            arguments.append(line);
        }
    }

    QJsonObject environment;
    const QStringList environmentLines = environmentEdit->toPlainText().split(QLatin1Char('\n'));
    for (const QString &line : environmentLines) {
        const QString trimmed = line.trimmed();
        if (trimmed.isEmpty()) {
            continue;
        }
        const int separator = trimmed.indexOf(QLatin1Char('='));
        if (separator <= 0) {
            QMessageBox::warning(this, tr("Invalid environment override"),
                                 tr("Each environment line must use KEY=VALUE syntax."));
            return;
        }
        const QString key = trimmed.left(separator).trimmed();
        const QString value = trimmed.mid(separator + 1);
        if (key.isEmpty()) {
            QMessageBox::warning(this, tr("Invalid environment override"),
                                 tr("Environment variable names cannot be empty."));
            return;
        }
        environment.insert(key, value);
    }

    const QJsonObject body{
        {QStringLiteral("backend_id"), backendId},
        {QStringLiteral("management"), QStringLiteral("managed")},
        {QStringLiteral("executable"), executable},
        {QStringLiteral("args"), arguments},
        {QStringLiteral("environment"), environment},
        {QStringLiteral("working_directory"), workingDirectoryEdit->text().trimmed()},
        {QStringLiteral("log_path"), logPathEdit->text().trimmed()},
        {QStringLiteral("auto_start"), autoStartCheck->isChecked()}
    };
    statusLabel_->setText(tr("Saving managed runtime registration through Core…"));
    api_->postJson(QStringLiteral("runtime/providers"), body);
}

void RuntimePage::removeSelectedRegistration()
{
    const QString backendId = selectedBackendId();
    const QJsonObject status = selectedStatus();
    if (backendId.isEmpty()
        || status.value(QStringLiteral("management")).toString() != QStringLiteral("managed")
        || status.value(QStringLiteral("state")).toString() == QStringLiteral("running")
        || status.value(QStringLiteral("state")).toString() == QStringLiteral("starting")
        || selectedRegistration().value(QStringLiteral("management")).toString()
            != QStringLiteral("managed")) {
        return;
    }

    const auto answer = QMessageBox::warning(
        this, tr("Remove managed runtime registration"),
        tr("Remove Romy's runtime registration for '%1'?\n\n"
           "This does not delete the backend record, models, model files or provider "
           "executable. The backend will become an external awareness-only entry and "
           "Romy will no longer offer lifecycle controls for it.")
            .arg(backendId),
        QMessageBox::Yes | QMessageBox::Cancel, QMessageBox::Cancel);
    if (answer != QMessageBox::Yes) {
        return;
    }
    statusLabel_->setText(tr("Removing runtime registration through Core…"));
    api_->deleteJson(QStringLiteral("runtime/providers/") + encodedPathSegment(backendId));
}
