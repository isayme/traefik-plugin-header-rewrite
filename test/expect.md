当前目录通过 docker compose 启动集成测试环境。

测试端口是 8090, 服务响应的是 json 格式，可以通过 jq 对结果进行校验。

预期如下：
# 访问 127.0.0.1:8090 地址，指定 header Host = echo1.localtest.me
## 测试 host
1. 预期响应体 host 字段值等于 not-echo1.localtest.me


# 访问 127.0.0.1:8090 地址，指定 header Host = echo2.localtest.me
## 测试 set
1. 请求时指定 header x-a 为随机值, 预期响应体 headers['X-A'] 值为 'v-a';
2. 请求时不指定 header x-a, 预期响应体 headers['X-A'] 值为 'x-a';

## 测试 add
1. 请求时指定 header x-d 为随机值, 预期响应体 headers['X-D'] 值为数组，且其中包含一个值 'x-d';
2. 请求时不指定 header x-d, 预期响应体 headers['X-D'] 值为 'x-d';

## 测试 replace
1. 请求时指定 header x-b 为随机值, 预期响应体 headers['X-B'] 值为 'v-b';
2. 请求时不指定 header x-b, 预期响应体 headers['X-B'] 不存在;

## 测试 remove
1. 请求时指定 header x-c 为随机值, 预期响应体 headers['X-C'] 不存在;
2. 请求时不指定 header x-c, 预期响应体 headers['X-C'] 不存在;

## 测试 remove glob 通配
1. 请求时指定 header x-proxy-host 和 x-proxy-port 为随机值, 预期响应体 headers['X-Proxy-Host'] 和 headers['X-Proxy-Port'] 不存在;
2. 请求时指定 header x-proxy-host 和 x-proxy-port 为随机值, 预期响应体 headers['X-Proxy-Host'] 和 headers['X-Proxy-Port'] 不存在;

# 访问 127.0.0.1:8090 地址，指定 header Host = echo3.localtest.me
## 测试响应 header set
1. 预期响应 header  x-AA 存在且值为 'v-aa';

## 测试响应 header replace
1. 预期响应 header  x-bb 不存在;

## 测试响应 header add
1. 预期响应 header  x-cc 存在且值为 'v-cc';

## 测试响应 header remove
1. 预期响应 header x-dd 不存在；

## 测试响应 header remove glob
1. 预期响应 header  x-ee-a 和 x-ee-b 不存在；

# 访问 127.0.0.1:8090 地址，指定 header Host = echo4.localtest.me
## 测试响应 header set
1. 预期响应 header  x-AA 存在且值为 'v-aa';
## 测试响应 header replace
1. 预期响应 header  x-bb 存在且值为 'v-bb';
## 测试响应 header add
1. 预期响应 header  x-cc 存在2个，且其中1个值为 'v-cc';
## 测试响应 header remove
1. 预期响应 header  x-dd 不存在；
## 测试响应 header remove glob
1. 预期响应 header  x-ee-a 和 x-ee-b 不存在；
