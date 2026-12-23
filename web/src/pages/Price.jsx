import { useEffect, useRef, useState } from 'react'
import { Table, Input, Button, Tag, Alert, Empty } from 'antd'
import { SearchOutlined, ExportOutlined } from '@ant-design/icons'
import { useSearchParams } from 'react-router-dom'
import { comparePrices, getSupportedTLDs } from '../api/price'
import { notify } from '../utils/toast'
import PageHead from '../components/PageHead'
import Panel from '../components/Panel'

function fmt(v, cur) {
  return `${cur === 'CNY' ? '¥' : '$'}${Number(v).toFixed(2)}`
}

export default function Price() {
  const [params] = useSearchParams()
  const [domain, setDomain] = useState('')
  const [prices, setPrices] = useState([])
  const [summary, setSummary] = useState(null)
  const [freeNote, setFreeNote] = useState('')
  const [loading, setLoading] = useState(false)
  const [tlds, setTlds] = useState([])

  const handleCompare = async (value) => {
    const d = String(value || domain).trim()
    if (!d) {
      notify('warning', '请输入域名')
      return
    }
    setLoading(true)
    try {
      const res = await comparePrices({ domain: d })
      setPrices(res.prices || [])
      setSummary(res.summary || null)
      if (res.free) {
        setFreeNote(`${res.domain} 使用免费公共后缀 .${res.tld}，没有商业注册或续费价格。`)
        notify('info', '这是免费二级域名，续费价为 0')
      } else {
        setFreeNote('')
        if (!res.prices || res.prices.length === 0) notify('info', '暂无该域名的比价数据')
      }
    } catch {
      /* interceptor */
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    getSupportedTLDs().then((res) => setTlds(res.tlds || [])).catch(() => {})
  }, [])

  const comparedRef = useRef(null)
  useEffect(() => {
    const d = params.get('domain')
    if (d && comparedRef.current !== d) {
      comparedRef.current = d
      setDomain(d)
      handleCompare(d)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [params])

  const lowest = (field) => {
    const nums = prices.map((p) => Number(p[field])).filter((n) => n > 0)
    if (nums.length === 0) return null
    return Math.min(...nums)
  }
  const mins = {
    register_price: lowest('register_price'),
    renew_price: lowest('renew_price'),
    transfer_price: lowest('transfer_price'),
  }
  const priceCell = (field, v, r, tag) => {
    const n = Number(v)
    const cheapest = prices.length > 1 && mins[field] != null && n === mins[field]
    return (
      <span>
        <span className="price-num" style={field === 'register_price' ? { color: '#dc2626' } : undefined}>{fmt(v, r.currency)}</span>
        {cheapest && <Tag color="success" style={{ marginLeft: 6, borderRadius: 4 }}>{tag}</Tag>}
      </span>
    )
  }
  const summaryCards = [
    { key: 'register', field: 'register_price', label: '最低新注册' },
    { key: 'renew', field: 'renew_price', label: '最低续费' },
    { key: 'transfer', field: 'transfer_price', label: '最低转入' },
  ]

  const columns = [
    {
      title: '注册商',
      dataIndex: 'registrar',
      key: 'registrar',
      width: 200,
      className: 'tbl-first',
      render: (v, r) => (
        <span>
          <span style={{ fontWeight: 500 }}>{v}</span>
          {r.reference && <Tag style={{ marginLeft: 8, borderRadius: 4 }}>参考</Tag>}
        </span>
      ),
    },
    { title: '后缀', dataIndex: 'tld', key: 'tld', width: 90, render: (v) => <Tag style={{ borderRadius: 4 }}>.{v}</Tag> },
    { title: '新注册', dataIndex: 'register_price', key: 'register_price', align: 'right', width: 170, render: (v, r) => priceCell('register_price', v, r, '注册最低') },
    { title: '续费', dataIndex: 'renew_price', key: 'renew_price', align: 'right', width: 170, render: (v, r) => priceCell('renew_price', v, r, '续费最低') },
    { title: '转移', dataIndex: 'transfer_price', key: 'transfer_price', align: 'right', width: 170, render: (v, r) => priceCell('transfer_price', v, r, '转入最低') },
    {
      title: '',
      key: 'action',
      width: 110,
      align: 'right',
      render: (_, r) => r.url && <Button type="link" size="small" href={r.url} target="_blank" rel="noreferrer">前往购买 <ExportOutlined /></Button>,
    },
  ]

  return (
    <div className="page">
      <PageHead title="域名比价" sub="多家注册商对比新注册、续费、转移三种价格。免费二级域名（如 .dpdns.org、.pp.ua、.eu.org）显示为免费。" />

      <div className="panel mb-16">
        <div className="panel-body price-toolbar">
          <Input
            size="large"
            placeholder="请输入域名，如 example.com"
            value={domain}
            onChange={(e) => setDomain(e.target.value)}
            onPressEnter={() => handleCompare()}
            style={{ maxWidth: 420 }}
          />
          <Button size="large" type="primary" icon={<SearchOutlined />} loading={loading} onClick={() => handleCompare()}>
            查询比价
          </Button>
        </div>
      </div>

      {freeNote && (
        <Alert type="info" showIcon closable={false} style={{ marginBottom: 16 }} message={freeNote} />
      )}
      {prices.length > 0 && (
        <Alert type="warning" showIcon closable={false} style={{ marginBottom: 16 }} message="当前价格为估算参考价（非实时注册商报价），已换算为人民币，仅用于比价参考。" />
      )}

      {prices.length > 0 && (
        <div className="panel mb-16">
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(180px, 1fr))' }}>
            {summaryCards.map((card) => {
              const row = summary?.[card.key]
              return (
                <div key={card.key} style={{ padding: '18px 24px' }}>
                  <div className="faint" style={{ fontSize: 12, marginBottom: 4 }}>{card.label}</div>
                  <div className="price-num" style={{ fontSize: 22, fontWeight: 650 }}>{row ? fmt(row[card.field], row.currency) : '-'}</div>
                  <div style={{ marginTop: 4 }}>{row?.registrar || '-'}</div>
                </div>
              )
            })}
          </div>
        </div>
      )}

      <div className="panel">
        <Table rowKey={(r, i) => `${r.registrar}-${r.tld}-${i}`} columns={columns} dataSource={prices} loading={loading} pagination={false} size="middle" scroll={{ x: 720 }} locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="请输入域名进行比价" /> }} />
      </div>

      <Panel className="mt-16" title="支持的域名后缀" body>
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8 }}>
            {tlds.map((t) => (
              <Tag
                key={t}
                style={{ borderRadius: 4, cursor: 'pointer', padding: '4px 10px' }}
                onClick={() => {
                  const head = String(domain || '').split('.')[0]
                  const next = head ? `${head}.${t}` : `.${t}`
                  setDomain(next)
                }}
              >
                .{t}
              </Tag>
            ))}
          </div>
      </Panel>
    </div>
  )
}
