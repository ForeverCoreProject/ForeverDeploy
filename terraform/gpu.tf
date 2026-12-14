################################################################################
# NVIDIA device plugin: advertises the GPU node's nvidia.com/gpu so a pod can request it. Only on the gpu node group
# (its label); tolerates that group's nvidia.com/gpu taint, which the chart tolerates by default.
################################################################################

resource "helm_release" "nvidia_device_plugin" {
  name       = "nvidia-device-plugin"
  namespace  = "kube-system"
  repository = "https://nvidia.github.io/k8s-device-plugin"
  chart      = "nvidia-device-plugin"
  version    = "0.17.1"

  values = [yamlencode({
    nodeSelector = { "forever/workload" = "gpu" }
  })]

  depends_on = [module.eks]
}
