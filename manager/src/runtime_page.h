#pragma once

#include "core_api_client.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QWidget>

class QLabel;
class QPlainTextEdit;
class QPushButton;
class QTableWidget;

class RuntimePage final : public QWidget
{
    Q_OBJECT

public:
    explicit RuntimePage(CoreApiClient *api, QWidget *parent = nullptr);
    void refresh();

private:
    void handleResponse(const QString &endpoint, const QJsonObject &response);
    void handleFailure(const QString &endpoint, const QString &message);
    void populate();
    void updateActions();
    QString selectedBackendId() const;
    QJsonObject selectedStatus() const;
    QJsonObject selectedRegistration() const;
    void showSelectedDetails();
    void startSelected();
    void stopSelected();
    void registerSelectedRuntime();
    void editSelectedRegistration();
    void openRegistrationDialog(bool createNew);
    void removeSelectedRegistration();

    CoreApiClient *api_ = nullptr;
    QLabel *modeLabel_ = nullptr;
    QLabel *statusLabel_ = nullptr;
    QTableWidget *table_ = nullptr;
    QPlainTextEdit *details_ = nullptr;
    QPushButton *registerButton_ = nullptr;
    QPushButton *startButton_ = nullptr;
    QPushButton *stopButton_ = nullptr;
    QPushButton *editButton_ = nullptr;
    QPushButton *removeButton_ = nullptr;
    QJsonObject runtimeStatus_;
    QJsonObject runtimeSettings_;
    QJsonArray ggufModels_;
    QString suggestedGgufDir_;
    bool haveStatus_ = false;
    bool haveSettings_ = false;
};
