#pragma once

#include "core_api_client.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QWidget>

class QComboBox;
class QGroupBox;
class QLabel;
class QLineEdit;
class QPushButton;
class QTableWidget;

class HomePage final : public QWidget
{
    Q_OBJECT

public:
    explicit HomePage(CoreApiClient *api, QWidget *parent = nullptr);
    void refresh();

signals:
    void openCatalogRequested();
    void openPipelinesRequested();
    void openAdvancedRuntimeRequested();

private:
    void handleResponse(const QString &endpoint, const QJsonObject &response);
    void handleFailure(const QString &endpoint, const QString &message);

    void populateSetup();
    void populateCoachOptions();
    void populateLivePipes();
    void populateCoachAdvice(const QJsonObject &advice);

    void setupRecommendedPipe();
    void installOrAssignCoach();
    void askCoach();
    void updateCoachButton();

    QJsonObject selectedCoachOption() const;
    QString preferredManagedOllamaBackendId() const;

    CoreApiClient *api_ = nullptr;
    QLabel *bannerTitle_ = nullptr;
    QLabel *bannerSummary_ = nullptr;
    QLabel *coachStatusLabel_ = nullptr;
    QLabel *statusLabel_ = nullptr;

    QGroupBox *setupGroup_ = nullptr;
    QTableWidget *detectedPipesTable_ = nullptr;
    QPushButton *setupPipeButton_ = nullptr;
    QTableWidget *coachTable_ = nullptr;
    QPushButton *installCoachButton_ = nullptr;

    QTableWidget *livePipesTable_ = nullptr;

    QLineEdit *taskInput_ = nullptr;
    QPushButton *askCoachButton_ = nullptr;
    QLabel *adviceSummaryLabel_ = nullptr;
    QTableWidget *adviceTable_ = nullptr;

    QJsonObject setupData_;
    QJsonArray detectedPipes_;
    QJsonArray coachOptions_;
    QJsonArray livePipes_;
    QString pendingPipeBackendId_;
    QJsonObject pendingPipeRuntime_;
};
