#pragma once

#include "core_api_client.h"

#include <QMainWindow>

class QLabel;
class QLineEdit;
class QPushButton;

class MainWindow final : public QMainWindow
{
    Q_OBJECT

public:
    explicit MainWindow(QWidget *parent = nullptr);

private:
    void buildUi();
    void loadSettings();
    void saveSettings();
    void checkCoreConnection();
    void refreshOverview();

    void handleApiResponse(const QString &endpoint, const QJsonObject &response);
    void handleApiFailure(const QString &endpoint, const QString &message);
    void showHealth(const QJsonObject &response);
    void showConnectionFailure(const QString &message);

    CoreApiClient apiClient_;

    QLineEdit *apiBaseUrlEdit_ = nullptr;
    QPushButton *checkConnectionButton_ = nullptr;
    QLabel *connectionStateLabel_ = nullptr;
    QLabel *serviceLabel_ = nullptr;
    QLabel *apiVersionLabel_ = nullptr;
    QLabel *checkedAtLabel_ = nullptr;
    QLabel *hardwareSummaryLabel_ = nullptr;
    QLabel *backendsSummaryLabel_ = nullptr;
    QLabel *runtimeSummaryLabel_ = nullptr;
    QLabel *jobsSummaryLabel_ = nullptr;
};
