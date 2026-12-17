#pragma once

#include "core_api_client.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QString>
#include <QWidget>

class QGroupBox;
class QLabel;
class QLineEdit;
class QPushButton;
class QTimer;
class QTableWidget;

class HomePage final : public QWidget
{
    Q_OBJECT

public:
    explicit HomePage(CoreApiClient *api, QWidget *parent = nullptr);
    void refresh();
    void launchSetupWizard();
    void setExpertMode(bool enabled);

signals:
    void openSetupWizardRequested();
    void openCatalogRequested();
    void openKnowledgeRequested();
    void openPipelinesRequested();
    void openImportsRequested();
    void openStorageRequested();
    void openAdvancedRuntimeRequested();
    void setupWizardCompleted();

private:
    void handleResponse(const QString &endpoint, const QJsonObject &response);
    void handleFailure(const QString &endpoint, const QString &message);

    void populateSetup();
    void populateLivePipes();
    void populateCoachAdvice(const QJsonObject &advice);
    void askCoach();

    CoreApiClient *api_ = nullptr;
    QLabel *bannerTitle_ = nullptr;
    QLabel *bannerSummary_ = nullptr;
    QLabel *coachStatusLabel_ = nullptr;
    QLabel *statusLabel_ = nullptr;

    QGroupBox *wizardCard_ = nullptr;
    QLabel *wizardHintLabel_ = nullptr;
    QPushButton *wizardButton_ = nullptr;

    QLabel *storageRootValueLabel_ = nullptr;
    QLabel *sharedModelsValueLabel_ = nullptr;
    QLabel *contextsValueLabel_ = nullptr;
    QLabel *coachSummaryValueLabel_ = nullptr;
    QLabel *discoveredValueLabel_ = nullptr;

    QGroupBox *livePipesGroup_ = nullptr;
    QPushButton *importsBtn_ = nullptr;
    QPushButton *advancedBtn_ = nullptr;
    QTableWidget *livePipesTable_ = nullptr;

    QLineEdit *taskInput_ = nullptr;
    QPushButton *askCoachButton_ = nullptr;
    QLabel *adviceSummaryLabel_ = nullptr;
    QTableWidget *adviceTable_ = nullptr;
    QTimer *agentPollTimer_ = nullptr;
    QString activeAgentJobId_;

    QJsonObject setupData_;
    QJsonArray livePipes_;
    bool autoPromptedWizard_ = false;
};
