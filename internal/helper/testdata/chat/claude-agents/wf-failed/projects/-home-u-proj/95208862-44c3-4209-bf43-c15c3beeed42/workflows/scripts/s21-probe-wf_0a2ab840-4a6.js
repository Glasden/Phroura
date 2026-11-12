export const meta = {
  name: 's21-probe',
  description: 'S21 probe workflow',
  phases: [{ title: 'One', detail: 'two agents' }, { title: 'Two' }],
}
phase('One')
const one = await parallel(['a', 'b'].map(k => () =>
  agent(`SCRIPT wf_${k} please`, { label: `one:${k}`, phase: 'One', model: 'sonnet' })))
throw new Error('s21 script error')
phase('Two')
const two = await agent('SCRIPT wf_c please', { label: 'two:c', phase: 'Two', model: 'sonnet' })
return { one, two }
