#pragma once

#include "core_api_client.h"

#include <QDialog>
#include <QJsonArray>
#include <QJsonObject>
#include <QList>

class QCheckBox;
class QComboBox;
class QLabel;
class QLineEdit;
class QPlainTextEdit;
class QPushButton;
class QStackedWidget;
class QTableWidget;

class SetupWizardDialog final : public QDialog
{
    Q_OBJECT

public:
    explicit SetupWizardDialog(CoreApiClient *api,
                               const QJsonObject &initialSetup,
                               QWidget *parent = nullptr);

signals:
    void setupCompleted();

private:
    void buildUi();
    QWidget *buildStep1Welcome();
    QWidget *buildStep2Storage();
    QWidget *buildStep3Capabilities();
    QWidget *buildStep4Review();

    void populateFromSetup(const QJsonObject &setup);
    void updateStorageTreePreview();
    void updateStepUi();
    void goBack();
    void goNextOrFinish();
    void requestPreview();
    void applySetup();

    void handleResponse(const QString &endpoint, const QJsonObject &response);
    void handleFailure(const QString &endpoint, const QString &message);

    QJsonObject buildPreviewPayload() const;
    QStringList selectedCapabilityIds() const;
    QString selectedCoachOverride() const;

    CoreApiClient *api_ = nullptr;
    QJsonObject setupData_;
    QJsonObject previewData_;
    bool applying_ = false;
    bool previewReady_ = false;
    bool hasStorageBlockers_ = false;

    QLabel *stepHeaderLabel_ = nullptr;
    QLabel *stepSubLabel_ = nullptr;
    QStackedWidget *steps_ = nullptr;
    QPushButton *backButton_ = nullptr;
    QPushButton *recheckButton_ = nullptr;
    QPushButton *nextButton_ = nullptr;
    QPushButton *cancelButton_ = nullptr;
    QLabel *statusLabel_ = nullptr;

    // Step 1: Welcome & Hardware
    QLabel *hwTierLabel_ = nullptr;
    QLabel *hwSummaryLabel_ = nullptr;
    QTableWidget *pipesTable_ = nullptr;
    QLabel *autoCoachLabel_ = nullptr;
    QCheckBox *overrideCoachCheck_ = nullptr;
    QComboBox *coachOverrideCombo_ = nullptr;

    // Step 2: Unified Storage Root
    QLineEdit *storageRootEdit_ = nullptr;
    QCheckBox *keepExistingModelsCheck_ = nullptr;
    QLineEdit *archivePathEdit_ = nullptr;
    QPlainTextEdit *treePreviewEdit_ = nullptr;

    // Step 3: Capabilities (User Choices)
    QWidget *capabilitiesContainer_ = nullptr;
    QList<QCheckBox *> capabilityChecks_;
    QLabel *discoveredNoticeLabel_ = nullptr;

    // Step 4: Review & Finish
    QPlainTextEdit *userChoicesEdit_ = nullptr;
    QPlainTextEdit *handledAutoEdit_ = nullptr;
    QLabel *warningsLabel_ = nullptr;
    QCheckBox *autoStartPipesCheck_ = nullptr;
    QCheckBox *pullCoachCheck_ = nullptr;
};
