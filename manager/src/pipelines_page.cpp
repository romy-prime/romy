#include "pipelines_page.h"

#include <QAbstractItemView>
#include <QBrush>
#include <QCheckBox>
#include <QColor>
#include <QComboBox>
#include <QGroupBox>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QJsonObject>
#include <QLabel>
#include <QPushButton>
#include <QSplitter>
#include <QTableWidget>
#include <QVBoxLayout>

namespace {

QTableWidgetItem *roCell(const QString &text)
{
    auto *item = new QTableWidgetItem(text);
    item->setFlags(item->flags() & ~Qt::ItemIsEditable);
    return item;
}

void setupGrid(QTableWidget *table, const QStringList &headers)
{
    table->setColumnCount(headers.size());
    table->setHorizontalHeaderLabels(headers);
    table->setSelectionBehavior(QAbstractItemView::SelectRows);
    table->setSelectionMode(QAbstractItemView::SingleSelection);
    table->setAlternatingRowColors(true);
    table->verticalHeader()->setVisible(false);
    table->setEditTriggers(QAbstractItemView::NoEditTriggers);
}

} // namespace

PipelinesPage::PipelinesPage(CoreApiClient *api, QWidget *parent)
    : QWidget(parent)
    , api_(api)
{
    auto *layout = new QVBoxLayout(this);
    layout->setSpacing(8);

    auto *intro = new QLabel(
        tr("Romy evaluates every installed model across your Romy-managed compute pipes against every pipeline."),
        this);
    intro->setObjectName(QStringLiteral("pageSubtitle"));
    intro->setWordWrap(true);
    layout->addWidget(intro);

    auto *splitter = new QSplitter(Qt::Vertical, this);
    splitter->setChildrenCollapsible(true);
    splitter->setHandleWidth(6);

    // Top: Pipeline Readiness
    auto *pipesGroup = new QGroupBox(tr("Pipelines && Auto-Selected Compute Pipes"), splitter);
    auto *pipesLayout = new QVBoxLayout(pipesGroup);
    pipelinesTable_ = new QTableWidget(pipesGroup);
    setupGrid(pipelinesTable_, {
        tr("Pipeline"), tr("Modality"), tr("Status"),
        tr("Recommended Pipe"), tr("Recommended Model"), tr("Details / Reason")
    });
    pipelinesTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    pipelinesTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    pipelinesTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    pipelinesTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    pipelinesTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    pipelinesTable_->horizontalHeader()->setSectionResizeMode(5, QHeaderView::Stretch);

    auto *pipesActions = new QHBoxLayout;
    auto *refreshBtn = new QPushButton(tr("Refresh Possibilities"), pipesGroup);
    auto *catalogBtn = new QPushButton(tr("Get Models / Tools in Sources Catalog →"), pipesGroup);
    pipesActions->addWidget(refreshBtn);
    pipesActions->addWidget(catalogBtn);
    pipesActions->addStretch(1);

    pipesLayout->addWidget(pipelinesTable_, 1);
    pipesLayout->addLayout(pipesActions);

    // Bottom: Installed Model x Pipeline Pairing Matrix
    auto *matrixGroup = new QGroupBox(tr("Installed Model × Pipeline Possibility Matrix"), splitter);
    auto *matrixLayout = new QVBoxLayout(matrixGroup);

    auto *filterRow = new QHBoxLayout;
    pipelineFilter_ = new QComboBox(matrixGroup);
    pipelineFilter_->addItem(tr("All pipelines"), QString());
    showIncompatibleCheck_ = new QCheckBox(tr("Show incompatible pairings"), matrixGroup);
    showIncompatibleCheck_->setChecked(true);
    filterRow->addWidget(new QLabel(tr("Filter pipeline:"), matrixGroup));
    filterRow->addWidget(pipelineFilter_);
    filterRow->addSpacing(12);
    filterRow->addWidget(showIncompatibleCheck_);
    filterRow->addStretch(1);
    matrixLayout->addLayout(filterRow);

    pairingsTable_ = new QTableWidget(matrixGroup);
    setupGrid(pairingsTable_, {
        tr("Pipeline"), tr("Compute Pipe"), tr("Installed Model"), tr("Compatibility"), tr("Reason")
    });
    pairingsTable_->horizontalHeader()->setSectionResizeMode(0, QHeaderView::ResizeToContents);
    pairingsTable_->horizontalHeader()->setSectionResizeMode(1, QHeaderView::ResizeToContents);
    pairingsTable_->horizontalHeader()->setSectionResizeMode(2, QHeaderView::ResizeToContents);
    pairingsTable_->horizontalHeader()->setSectionResizeMode(3, QHeaderView::ResizeToContents);
    pairingsTable_->horizontalHeader()->setSectionResizeMode(4, QHeaderView::Stretch);
    matrixLayout->addWidget(pairingsTable_, 1);

    splitter->addWidget(pipesGroup);
    splitter->addWidget(matrixGroup);
    splitter->setStretchFactor(0, 1);
    splitter->setStretchFactor(1, 2);
    splitter->setSizes({320, 380});
    layout->addWidget(splitter, 1);

    statusLabel_ = new QLabel(tr("Ready"), this);
    statusLabel_->setObjectName(QStringLiteral("pageSubtitle"));
    statusLabel_->setWordWrap(true);
    layout->addWidget(statusLabel_);

    connect(refreshBtn, &QPushButton::clicked, this, &PipelinesPage::refresh);
    connect(catalogBtn, &QPushButton::clicked, this, &PipelinesPage::openCatalogRequested);
    connect(pipelineFilter_, qOverload<int>(&QComboBox::currentIndexChanged),
            this, [this](int) { populatePairings(); });
    connect(showIncompatibleCheck_, &QCheckBox::toggled,
            this, [this](bool) { populatePairings(); });

    if (api_) {
        connect(api_, &CoreApiClient::requestSucceeded, this, &PipelinesPage::handleResponse);
        connect(api_, &CoreApiClient::requestFailed, this, &PipelinesPage::handleFailure);
    }
}

void PipelinesPage::refresh()
{
    if (!api_) {
        return;
    }
    statusLabel_->setText(tr("Evaluating installed models against every Romy pipeline…"));
    api_->getJson(QStringLiteral("advisor/matrix"));
}

void PipelinesPage::handleResponse(const QString &endpoint, const QJsonObject &response)
{
    if (endpoint != QStringLiteral("advisor/matrix")) {
        return;
    }
    const QJsonObject matrix = response.value(QStringLiteral("matrix")).toObject();
    pipelines_ = matrix.value(QStringLiteral("pipelines")).toArray();
    pairings_ = matrix.value(QStringLiteral("pairings")).toArray();
    populatePipelines();
    populatePairings();
    statusLabel_->setText(
        tr("Evaluated %1 pipeline(s) and %2 installed model pairing(s).")
            .arg(pipelines_.size())
            .arg(pairings_.size()));
}

void PipelinesPage::handleFailure(const QString &endpoint, const QString &message)
{
    if (endpoint == QStringLiteral("advisor/matrix")) {
        statusLabel_->setText(tr("Could not load pipeline matrix: %1").arg(message));
    }
}

void PipelinesPage::populatePipelines()
{
    const QString prevFilter = pipelineFilter_->currentData().toString();
    pipelineFilter_->blockSignals(true);
    pipelineFilter_->clear();
    pipelineFilter_->addItem(tr("All pipelines"), QString());

    pipelinesTable_->setRowCount(pipelines_.size());
    for (int row = 0; row < pipelines_.size(); ++row) {
        const QJsonObject eval = pipelines_.at(row).toObject();
        const QJsonObject pipe = eval.value(QStringLiteral("pipeline")).toObject();
        const bool available = eval.value(QStringLiteral("available")).toBool();
        const QJsonObject rec = eval.value(QStringLiteral("recommended")).toObject();
        const QString id = pipe.value(QStringLiteral("id")).toString();
        const QString name = pipe.value(QStringLiteral("name")).toString(id);
        pipelineFilter_->addItem(name, id);

        const QString pipeLabel = available
            ? rec.value(QStringLiteral("display_label")).toString(rec.value(QStringLiteral("backend_id")).toString())
            : tr("—");
        const QString model = available ? rec.value(QStringLiteral("model")).toString() : tr("—");
        const QString detail = available
            ? rec.value(QStringLiteral("reason")).toString()
            : eval.value(QStringLiteral("unavailable_reason")).toString();

        QList<QTableWidgetItem *> cols = {
            roCell(name),
            roCell(pipe.value(QStringLiteral("modality")).toString()),
            roCell(available ? tr("Ready") : tr("Unavailable")),
            roCell(pipeLabel),
            roCell(model),
            roCell(detail),
        };
        for (int c = 0; c < cols.size(); ++c) {
            if (!available) {
                cols[c]->setFlags(cols[c]->flags() & ~Qt::ItemIsSelectable);
                cols[c]->setForeground(QBrush(QColor(QStringLiteral("#64748b"))));
            } else if (c == 2) {
                cols[c]->setForeground(QBrush(QColor(QStringLiteral("#6ee7b7"))));
            }
            pipelinesTable_->setItem(row, c, cols[c]);
        }
    }
    const int idx = pipelineFilter_->findData(prevFilter);
    pipelineFilter_->setCurrentIndex(idx >= 0 ? idx : 0);
    pipelineFilter_->blockSignals(false);
}

void PipelinesPage::populatePairings()
{
    const QString filterId = pipelineFilter_->currentData().toString();
    const bool showIncompat = showIncompatibleCheck_->isChecked();
    pairingsTable_->setRowCount(0);

    for (const QJsonValue &v : pairings_) {
        const QJsonObject p = v.toObject();
        const bool suitable = p.value(QStringLiteral("suitable")).toBool();
        if (!showIncompat && !suitable) {
            continue;
        }
        if (!filterId.isEmpty() && p.value(QStringLiteral("pipeline_id")).toString() != filterId) {
            continue;
        }
        const int row = pairingsTable_->rowCount();
        pairingsTable_->insertRow(row);
        QList<QTableWidgetItem *> cols = {
            roCell(p.value(QStringLiteral("pipeline_name")).toString(p.value(QStringLiteral("pipeline_id")).toString())),
            roCell(p.value(QStringLiteral("display_label")).toString(p.value(QStringLiteral("backend_id")).toString())),
            roCell(p.value(QStringLiteral("model")).toString()),
            roCell(suitable ? tr("Compatible") : tr("Not compatible")),
            roCell(p.value(QStringLiteral("reason")).toString()),
        };
        for (int c = 0; c < cols.size(); ++c) {
            if (!suitable) {
                cols[c]->setFlags(cols[c]->flags() & ~Qt::ItemIsSelectable);
                cols[c]->setForeground(QBrush(QColor(QStringLiteral("#64748b"))));
            } else if (c == 3) {
                cols[c]->setForeground(QBrush(QColor(QStringLiteral("#6ee7b7"))));
            }
            pairingsTable_->setItem(row, c, cols[c]);
        }
    }
}
