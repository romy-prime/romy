#pragma once

#include <QJsonObject>
#include <QNetworkAccessManager>
#include <QObject>
#include <QUrl>

class CoreApiClient final : public QObject
{
    Q_OBJECT

public:
    explicit CoreApiClient(QObject *parent = nullptr);

    void setBaseUrl(const QUrl &url);
    QUrl baseUrl() const;
    void checkHealth();

    static QUrl endpointUrl(const QUrl &baseUrl, const QString &endpoint);

signals:
    void healthCheckSucceeded(const QJsonObject &response);
    void healthCheckFailed(const QString &message);

private:
    QNetworkAccessManager network_;
    QUrl baseUrl_;
};
