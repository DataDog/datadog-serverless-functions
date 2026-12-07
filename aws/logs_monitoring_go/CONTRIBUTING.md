# Contributing to the Datadog Forwarder

Welcome! We are glad that you want to contribute to our project!

If you would like to discuss a feature or bug fix before implementing, find us in the `#serverless` channel of the [Datadog Slack community][11].

Follow the guidelines below to make pull request:
1. Fork, clone, and create a branch:
    ```bash
    git clone git@github.com:<your-username>/datadog-serverless-functions.git
    cd datadog-serverless-functions
    git checkout -b <my-branch>
    cd aws/logs_monitoring_go
    ```
2. Make code changes.
3. Build with your local changes.
    ```bash
    make package
    ```
4. Run the tests.
    ```bash
    make test
    ```
    If needed, you can update the snapshots:
    ```bash
    go test ./cmd/forwarder/... -update
    ```
5. Update your **testing** Forwarder with the modified code and ensure you get what you expect:
    ```bash
   FUNCTION_NAME=<forwarder_name> REGION=<forwarder_region> make deploy 
    ```
6. Push to your fork and [submit a pull request][12].

And don't forget to sign your commits.

[11]: https://chat.datadoghq.com/
[12]: https://github.com/DataDog/datadog-serverless-functions/pulls
