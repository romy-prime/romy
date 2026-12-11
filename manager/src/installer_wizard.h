#pragma once

#include "core_api_client.h"

#include <QDialog>
#include <QJsonArray>
#include <QJsonObject>

class QCheckBox;
class QComboBox;
class QLabel;
class QLineEdit;
class QPlainTextEdit;
class QProcess;
class QPushButton;
class QRadioButton;
class QSpinBox;
class QStackedWidget;
class QTableWidget;

class InstallerWizardDialog final : public QDialog
{
    Q_OBJECT

public:
    explicit InstallerWizardDialog(CoreApiClient *api = nullptr, QWidget *parent = nullptr);
    ~InstallerWizardDialog() override;

    static QString findProvisionBinary();

signals:
    void installationCompleted();

private:
    void buildUi();
    QWidget *buildStep1Inspect();
    QWidget *buildStep2Storage();
    QWidget *buildStep3MemoryAndConf();
    QWidget *buildStep4Review();
    QWidget *buildStep5Result();

    void updateStepUi();
    void goBack();
    void goNextOrInstall();

    void runInspect();
    void runValidate();
    void runApply();

    QJsonObject buildPlanJson() const;
    QString writePlanTempFile(const QJsonObject &plan);
    void populateInspectData(const QJsonObject &report);
    void populatePartitionCombos();
    void updateStorageControls();
    void updateFastPartitionDetails();
    void updateDeepPartitionDetails();
    void populateValidationResult(const QJsonObject &report);
    void populateApplyResult(const QJsonObject &report, const QString &stderrText, int exitCode);
    void runPostInstallCoachAutoSetup();
    void handleCoreResponse(const QString &endpoint, const QJsonObject &response);
    void handleCoreFailure(const QString &endpoint, const QString &message);

    CoreApiClient *api_ = nullptr;
    QString provisionBinary_;
    QString lastPlanFilePath_;
    QJsonObject inspectData_;
    QJsonArray devices_;
    QJsonObject validationData_;
    bool validationPassed_ = false;
    bool busy_ = false;
    bool installVerified_ = false;
    bool coachAutoSetupPending_ = false;

    QProcess *activeProc_ = nullptr;

    QLabel *stepHeaderLabel_ = nullptr;
    QLabel *stepSubLabel_ = nullptr;
    QStackedWidget *steps_ = nullptr;
    QLabel *statusLabel_ = nullptr;
    QPushButton *cancelButton_ = nullptr;
    QPushButton *backButton_ = nullptr;
    QPushButton *nextButton_ = nullptr;

    // Step 1: Inspection
    QTableWidget *statusTable_ = nullptr;
    QLabel *hostRamLabel_ = nullptr;
    QLabel *inspectNotesLabel_ = nullptr;
    QPushButton *rescanButton_ = nullptr;

    // Step 2: Storage Architecture
    QComboBox *scopeCombo_ = nullptr;
    QLineEdit *primaryRootEdit_ = nullptr;
    QRadioButton *topoSingleRadio_ = nullptr;
    QRadioButton *topoFastRadio_ = nullptr;
    QRadioButton *topoDeepRadio_ = nullptr;
    QRadioButton *topoBothRadio_ = nullptr;

    QWidget *fastPanel_ = nullptr;
    QComboBox *fastPartCombo_ = nullptr;
    QLineEdit *fastMountEdit_ = nullptr;
    QCheckBox *fastFormatCheck_ = nullptr;
    QComboBox *fastFsCombo_ = nullptr;

    QWidget *deepPanel_ = nullptr;
    QComboBox *deepPartCombo_ = nullptr;
    QLineEdit *deepMountEdit_ = nullptr;
    QCheckBox *deepFormatCheck_ = nullptr;
    QComboBox *deepFsCombo_ = nullptr;

    QTableWidget *devicesTable_ = nullptr;

    // Step 3: Volatile Memory Tier & Config Preview
    QCheckBox *memTierEnabledCheck_ = nullptr;
    QSpinBox *memTierSizeSpin_ = nullptr;
    QLineEdit *memTierMountEdit_ = nullptr;
    QLabel *memTierHintLabel_ = nullptr;
    QCheckBox *cleanupLegacyDropInCheck_ = nullptr;
    QCheckBox *resetLegacyStateCheck_ = nullptr;
    QCheckBox *autoWireCoachCheck_ = nullptr;
    QPlainTextEdit *confPreviewEdit_ = nullptr;

    // Step 4: Review & Authorize
    QPlainTextEdit *actionsEdit_ = nullptr;
    QLabel *validationBannerLabel_ = nullptr;
    QCheckBox *authorizeCheck_ = nullptr;

    // Step 5: Verification & Complete
    QLabel *resultHeadlineLabel_ = nullptr;
    QTableWidget *verifyTable_ = nullptr;
    QPlainTextEdit *applyLogEdit_ = nullptr;
};
