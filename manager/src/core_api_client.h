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
    void getJson(const QString &endpoint);

    static QUrl endpointUrl(const QUrl &baseUrl, const QString &endpoint);

signals:
    void requestSucceeded(const QString &endpoint, const QJsonObject &response);
    void requestFailed(const QString &endpoint, const QString &message);

private:
    QNetworkAccessManager network_;
    QUrl baseUrl_;
};
