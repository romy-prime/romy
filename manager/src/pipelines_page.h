#pragma once

#include "core_api_client.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QWidget>

class QCheckBox;
class QComboBox;
class QLabel;
class QTableWidget;

class PipelinesPage final : public QWidget
{
    Q_OBJECT

public:
    explicit PipelinesPage(CoreApiClient *api, QWidget *parent = nullptr);
    void refresh();

signals:
    void openCatalogRequested();

private:
    void handleResponse(const QString &endpoint, const QJsonObject &response);
    void handleFailure(const QString &endpoint, const QString &message);
    void populatePipelines();
    void populatePairings();

    CoreApiClient *api_ = nullptr;
    QLabel *statusLabel_ = nullptr;
    QTableWidget *pipelinesTable_ = nullptr;
    QComboBox *pipelineFilter_ = nullptr;
    QCheckBox *showIncompatibleCheck_ = nullptr;
    QTableWidget *pairingsTable_ = nullptr;

    QJsonArray pipelines_;
    QJsonArray pairings_;
};
