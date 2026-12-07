#pragma once
#include "core_api_client.h"
#include <QJsonArray>
#include <QJsonObject>
#include <QWidget>
class QLabel;
class QTableWidget;
class AssignmentsPage final : public QWidget
{
    Q_OBJECT
public:
    explicit AssignmentsPage(CoreApiClient *api, QWidget *parent = nullptr);
    void refresh();
private:
    void handleResponse(const QString &endpoint, const QJsonObject &response);
    void handleFailure(const QString &endpoint, const QString &message);
    void populate();
    bool isBackendManaged(const QString &backendId) const;
    void assignSelected();
    void clearSelected();
    CoreApiClient *api_ = nullptr;
    QTableWidget *table_ = nullptr;
    QLabel *status_ = nullptr;
    QJsonArray capabilities_;
    QJsonObject assignments_;
    QJsonArray backends_;
    QJsonArray runtimeProviders_;
    QJsonArray inventory_;
};
