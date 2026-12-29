import {test} from 'node:test'
import assert from 'node:assert/strict'
import {summarize} from '../web/analytics.mjs'

test('retained attempts separate failures, spending and outstanding holds',()=>{
  const event={Provider:'OR',Target:'A',Agent:'dev',At:10,Input:12,Output:4,Cached:5,MS:100,Status:'confirmed',Cost:1}
  const events=[event,{...event,At:9},{...event,Status:'estimated',Cost:2,MS:300},
    {...event,Status:'pending',Cost:8,MS:0},{...event,Status:'unresolved',Cost:4,MS:500,Outcome:'failed'},
    {...event,Status:'HTTP 429',Cost:0,MS:100},{...event,Status:'reconciled',Cost:1,Outcome:'failed',MS:200}]
  assert.deepEqual(summarize(events,'Provider',10),[
    {name:'OR',attempts:6,failed:3,input:72,output:24,cached:30,mean:240,p95:500,spend:4,held:12}
  ])
})
test('old entries, grouping, unknown duration and empty periods',()=>{
  const e={Agent:'bot',Target:'tiny',At:7,Input:0,Output:0,Cached:0,Cost:0,MS:0,Status:'pending'}
  assert.equal(summarize([e],'Provider',0)[0].name,'Unknown')
  assert.equal(summarize([e],'Agent',0)[0].mean,null)
  assert.equal(summarize([e],'Target',0)[0].name,'tiny')
  assert.deepEqual(summarize([e],'Agent',8),[])
})
