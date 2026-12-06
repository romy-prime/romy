#include "core_api_client.h"

#include <QJsonDocument>
#include <QJsonParseError>
#include <QNetworkReply>
#include <QNetworkRequest>
#include <QTimer>

CoreApiClient::CoreApiClient(QObject *parent)
    : QObject(parent),
      baseUrl_(QStringLiteral("http://127.0.0.1:8092/api/v1"))
{
}

void CoreApiClient::setBaseUrl(const QUrl &url)
{
    baseUrl_ = url;
}

QUrl CoreApiClient::baseUrl() const
{
    return baseUrl_;
}

QUrl CoreApiClient::endpointUrl(const QUrl &baseUrl, const QString &endpoint)
{
    QUrl result = baseUrl;

    QString basePath = result.path();
    while (basePath.endsWith(QLatin1Char('/'))) {
        basePath.chop(1);
    }

    QString endpointPath = endpoint;
    while (endpointPath.startsWith(QLatin1Char('/'))) {
        endpointPath.remove(0, 1);
    }

    if (!basePath.endsWith(QLatin1Char('/'))) {
        basePath.append(QLatin1Char('/'));
    }

    result.setPath(basePath + endpointPath);
    result.setQuery(QString());
    result.setFragment(QString());
    return result;
}

void CoreApiClient::checkHealth()
{
    const QString scheme = baseUrl_.scheme().toLower();
    if (!baseUrl_.isValid()
        || baseUrl_.host().isEmpty()
        || (scheme != QStringLiteral("http") && scheme != QStringLiteral("https"))) {
        emit healthCheckFailed(
            tr("The Core API URL must be a valid HTTP or HTTPS URL."));
        return;
    }

    QNetworkRequest request(endpointUrl(baseUrl_, QStringLiteral("health")));
    request.setHeader(QNetworkRequest::UserAgentHeader,
                      QStringLiteral("RomyManager"));
    request.setRawHeader(QByteArrayLiteral("Accept"), QByteArrayLiteral("application/json"));

    QNetworkReply *reply = network_.get(request);
    auto *timeout = new QTimer(reply);
    timeout->setSingleShot(true);
    connect(timeout, &QTimer::timeout, reply, [reply]() {
        reply->setProperty("romyRequestTimedOut", true);
        reply->abort();
    });
    timeout->start(10000);

    connect(reply, &QNetworkReply::finished, this, [this, reply, timeout]() {
        timeout->stop();
        const QByteArray payload = reply->readAll();

        if (reply->property("romyRequestTimedOut").toBool()) {
            emit healthCheckFailed(tr("The Core health check timed out."));
            reply->deleteLater();
            return;
        }

        QJsonParseError parseError;
        const QJsonDocument document = QJsonDocument::fromJson(payload, &parseError);

        if (reply->error() != QNetworkReply::NoError) {
            QString detail = reply->errorString();
            if (document.isObject()) {
                const QString serverError = document.object()
                                                .value(QStringLiteral("error"))
                                                .toString();
                if (!serverError.isEmpty()) {
                    detail = serverError;
                }
            }

            const int statusCode = reply->attribute(
                QNetworkRequest::HttpStatusCodeAttribute).toInt();
            if (statusCode > 0) {
                emit healthCheckFailed(
                    tr("Core returned HTTP %1: %2").arg(statusCode).arg(detail));
            } else {
                emit healthCheckFailed(detail);
            }

            reply->deleteLater();
            return;
        }

        if (parseError.error != QJsonParseError::NoError || !document.isObject()) {
            emit healthCheckFailed(tr("Core returned an invalid health response."));
            reply->deleteLater();
            return;
        }

        const QJsonObject response = document.object();
        if (!response.value(QStringLiteral("ok")).toBool()
            || response.value(QStringLiteral("service")).toString()
                != QStringLiteral("romy-core")) {
            emit healthCheckFailed(
                tr("The endpoint responded, but it is not a healthy Romy Core service."));
            reply->deleteLater();
            return;
        }

        emit healthCheckSucceeded(response);
        reply->deleteLater();
    });
}
