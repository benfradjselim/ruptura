# OpenShift plugin not visible

**Symptom:** **Observe > Ruptures** is not in the OpenShift console.

The commands use an instance named `ruptura` in the namespace `ruptura`. On OpenShift, `oc` takes the same arguments as `kubectl`.

## Command to run

```bash
kubectl api-resources --api-group=route.openshift.io
kubectl -n ruptura get rupturainstance ruptura -o jsonpath='{.spec.output.consolePlugin}{"\n"}{.status.message}{"\n"}'
kubectl -n ruptura get deployments
```

## Causes and solutions

### The cluster is not OpenShift

The first command lists no resource. `output.consolePlugin.enabled: true` is then accepted and does nothing, without a message.

**Solution:** use the web console of Ruptura:

```bash
kubectl -n ruptura get service ruptura-console
```

### The plugin is not enabled in the instance

The second command does not show `"enabled":true`. The default is `false`.

**Solution:**

```bash
kubectl -n ruptura patch rupturainstance ruptura --type merge -p '{"spec":{"output":{"consolePlugin":{"enabled":true}}}}'
```

### The plugin is not enabled in OpenShift

The Deployment `ruptura-console-plugin` is there, but a cluster administrator must also allow the plugin in the OpenShift console.

**Check:** the list must hold `ruptura`.

```bash
oc get consoles.operator.openshift.io cluster -o jsonpath='{.spec.plugins}{"\n"}'
```

**Solution:** set `ruptura` to Enabled as in [Enable it](../console-plugin.md#enable-it), then reload the page.

### Another instance already provides it

The message is `console plugin already provided by <namespace>/<name>`. There is one plugin per cluster.

**Solution:** use that one, or turn it off there first.

### The cluster is too old

The plugin needs OpenShift 4.16 or later. Use the web console of Ruptura on older versions.

### The page is there but empty

You see only the namespaces where you may list pods. The reliability audit covers the whole cluster, so its first page needs that right in every namespace.
